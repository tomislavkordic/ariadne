package agent

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"clew/internal/execfind"
	"clew/internal/sysproc"
	"clew/internal/textutil"
)

// resolver locates one agent CLI binary: the config pin (`<name>_path`, which
// wins when usable), then a cached detection, then exec.LookPath, then the
// well-known install directories. ONE type serves every adapter
// (claudeResolver, codexResolver), so the rules below — the fallback order,
// the detection cache, the log-once pin warning — exist in one place and a
// change to them reaches both CLIs.
//
// Why this is more than exec.LookPath: a macOS .app launched from Finder or
// /Applications inherits launchd's minimal PATH (/usr/bin:/bin:/usr/sbin:/sbin),
// NOT the user's shell PATH. claude installs to ~/.local/bin (native installer),
// a Homebrew prefix, or an npm/nvm prefix — none of which are on launchd's PATH
// — so a plain LookPath fails in the built app even though claude runs fine in a
// terminal (and under `wails dev`, which is launched from a shell and inherits
// its PATH). The fallback is the login shell's PATH, then the well-known
// install locations. A successful lookup is cached; a miss is re-probed against
// LookPath and the well-known dirs, so installing a CLI to a standard location
// needs no restart — but the login-shell PATH is captured once per app
// lifetime (see loginShellPATH), so a binary reachable ONLY via a PATH entry
// added to the shell rc after launch stays unfound until restart.
type resolver struct {
	name string // the binary's name; also the config key's stem ("<name>_path")

	mu       sync.Mutex
	path     string // cached successful detection
	override string // config.json <name>_path; wins over detection when usable
	warned   string // the override value already logged as unusable (log once per value)
}

var (
	claudeResolver = &resolver{name: "claude"}
	codexResolver  = &resolver{name: "codex"}
)

// setPath pins the binary resolve returns, or clears the pin with "". Called at
// startup from config and again whenever Settings saves, so a corrected path
// takes effect without a restart — unlike the engine's limits, nothing captures
// this at construction. Clearing the detection cache is part of the contract:
// without it a path resolved before the pin would keep winning.
func (r *resolver) setPath(p string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.override = p
	r.path = ""
	r.warned = ""
}

// overridePath is the pin as configured, usable or not (Detect words the
// difference).
func (r *resolver) overridePath() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.override
}

func (r *resolver) resolve() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.override != "" {
		if execfind.IsExecutable(r.override) {
			return r.override
		}
		// Configured but unusable (moved or chmod'd since it was saved). Fall
		// through to detection rather than failing every run: a working app that
		// ignored one stale setting beats a dead one that obeyed it. Logged ONCE
		// per pin value: Available() runs at every enqueue, every Generate-with
		// open and every detection, and the same line dozens of times a session
		// buried the diagnostics clew.log exists for.
		if r.warned != r.override {
			r.warned = r.override
			log.Printf("clew: configured %s_path %q is not executable; falling back to auto-detection", r.name, r.override)
		}
	}
	if r.path != "" {
		if execfind.IsExecutable(r.path) {
			return r.path
		}
		r.path = "" // moved/uninstalled — re-probe
	}
	if p, err := exec.LookPath(r.name); err == nil {
		r.path = p
		return p
	}
	if p := execfind.InDirs(candidateDirs(), r.name); p != "" {
		r.path = p
		return p
	}
	return ""
}

// SetClaudePath pins the claude binary (config.json claude_path), "" clears it.
func SetClaudePath(path string) { claudeResolver.setPath(path) }

// SetCodexPath pins the codex binary (config.json codex_path), "" clears it.
// Same contract as SetClaudePath; codex installs via npm/nvm prefixes, all
// covered by candidateDirs.
func SetCodexPath(path string) { codexResolver.setPath(path) }

func resolveClaude() string { return claudeResolver.resolve() }
func resolveCodex() string  { return codexResolver.resolve() }

// candidateDirs lists directories to search when claude is not on the inherited
// PATH, most-authoritative first: the user's login-shell PATH, then well-known
// install locations.
func candidateDirs() []string {
	dirs := loginShellPATH()
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs,
			filepath.Join(home, ".local", "bin"),      // claude native installer
			filepath.Join(home, ".claude", "local"),   // older local install
			filepath.Join(home, ".npm-global", "bin"), // npm -g custom prefix
		)
	}
	dirs = append(dirs,
		"/opt/homebrew/bin", // Apple-silicon Homebrew
		"/usr/local/bin",    // Intel Homebrew / manual installs
	)
	// Windows npm installs global shims under %APPDATA%\npm (harmless empty
	// elsewhere). The unix paths above simply never exist there.
	if appData := os.Getenv("APPDATA"); appData != "" {
		dirs = append(dirs, filepath.Join(appData, "npm"))
	}
	return dirs
}

// loginShellPATH asks the user's login shell for its PATH, split into dirs, and
// caches the result for the app's lifetime. GUI apps don't inherit that PATH; an
// interactive login shell (-ilc) sources both the profile and the rc file, where
// PATH is commonly extended (nvm, asdf, custom prefixes). The value is fenced
// with markers so shell/rc banner noise can't be mistaken for a path entry, and
// a timeout guards a shell that hangs.
var (
	shellPathOnce sync.Once
	shellPathDirs []string
)

func loginShellPATH() []string {
	shellPathOnce.Do(func() {
		if runtime.GOOS == "windows" {
			return // no login-shell PATH concept; LookPath + candidateDirs cover it
		}
		shell := os.Getenv("SHELL")
		if shell == "" {
			shell = "/bin/zsh" // macOS default since Catalina; Linux still honors $SHELL above
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		// Capped like every other retained subprocess stream (the bounded-ingest
		// invariant): the timeout bounds how LONG a hung rc can stall us, not how
		// MUCH a chatty one can print first, and a login shell runs arbitrary
		// user rc files. 64 KiB dwarfs any real PATH. Head(), not String() —
		// this output is parsed, and String()'s "+N more bytes" note would land
		// inside the fenced value it exists to annotate.
		out := &textutil.CapWriter{Max: 64 << 10}
		// Separate flags, not a clustered -ilc: bash and zsh take either, and
		// a Linux user's $SHELL may be fish or another shell whose option
		// parsing is not assumed here.
		cmd := exec.CommandContext(ctx, shell, "-i", "-l", "-c",
			`printf "__CLEW_PATH__%s__END__" "$PATH"`)
		cmd.Stdout = out
		// The timeout alone kills only the shell. Stdout here is not an
		// *os.File, so os/exec copies it through a pipe and Run waits for pipe
		// EOF — an rc-spawned background child inheriting stdout would hold it
		// open past the shell's death and park Run forever, with the first
		// caller holding its resolver's mu and every later resolution — of
		// either CLI — blocking on this Once regardless. Group+KillTree
		// take the rc's children down with the shell, and WaitDelay
		// force-closes the pipe if one escaped the group — the same pairing
		// the adapters use (claudecode.go, codex.go).
		sysproc.Group(cmd)
		cmd.Cancel = func() error { return sysproc.KillTree(cmd) }
		cmd.WaitDelay = time.Second
		// ErrWaitDelay is the pipe-holder case with the shell itself already
		// exited 0 — the PATH is complete and fenced in the buffer, so parse
		// it rather than discard it (parseShellPATH returns nil on missing
		// markers, so a partial print cannot mis-parse). Any other failure
		// gives up, with a log line: this result is cached for the process
		// lifetime, and a silently empty login-shell PATH downgrades agent
		// resolution to the well-known dirs with nothing in clew.log to say why.
		if err := cmd.Run(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
			log.Printf("clew: login-shell PATH probe failed (%s): %v", shell, err)
			return
		}
		shellPathDirs = parseShellPATH(out.Head())
	})
	return shellPathDirs
}

// parseShellPATH extracts the PATH list from the fenced login-shell output. The
// __CLEW_PATH__…__END__ markers let us ignore shell/rc banner noise printed
// around our value; missing or malformed markers yield nil.
func parseShellPATH(out string) []string {
	const open, close = "__CLEW_PATH__", "__END__"
	i := strings.Index(out, open)
	if i < 0 {
		return nil
	}
	// The close marker is searched AFTER the open one: an rc banner that
	// happened to print "__END__" before our value would otherwise yield a
	// wrong slice (or nil) and silently downgrade resolution.
	val := out[i+len(open):]
	j := strings.Index(val, close)
	if j < 0 {
		return nil
	}
	return filepath.SplitList(val[:j])
}

// LookPathUser finds an executable by name the way a user's terminal would: the
// inherited PATH first (exec.LookPath), then the login shell's PATH and the
// well-known install directories (candidateDirs). It exists for the OTHER
// binaries the app launches by bare name — the editor (`code`, a configured
// `zed {file}`) — which had the launchd problem the agent resolvers solve:
// from a Finder launch `code` is not on PATH, so "Open in editor" fell to
// TextEdit on a machine with VS Code installed, and Settings refused a plainly
// typed editor as "not found on PATH" while it worked from a terminal. Returns
// the absolute path and true, or "" and false.
func LookPathUser(name string) (string, bool) {
	if p, err := exec.LookPath(name); err == nil {
		return p, true
	}
	if p := execfind.InDirs(candidateDirs(), name); p != "" {
		return p, true
	}
	return "", false
}

// agentEnv is the child environment for an agent-CLI invocation (any adapter):
// the inherited environment with the binary's own directory and the login-shell
// PATH prepended, so an agent that shells out (git, node, ripgrep) can resolve
// those tools even when the app itself was launched with launchd's minimal PATH.
func agentEnv(bin string) []string {
	seen := map[string]bool{}
	var dirs []string
	add := func(list []string) {
		for _, d := range list {
			if d == "" || seen[d] {
				continue
			}
			seen[d] = true
			dirs = append(dirs, d)
		}
	}
	add([]string{filepath.Dir(bin)})
	add(candidateDirs())
	add(filepath.SplitList(os.Getenv("PATH")))

	newPATH := "PATH=" + strings.Join(dirs, string(os.PathListSeparator))
	env := os.Environ()
	for i, kv := range env {
		// Case-insensitive: a Windows environment spells the key "Path=", and
		// a case-sensitive match appended a second PATH entry — which worked
		// only because Go keeps the LAST case-insensitive duplicate there.
		if len(kv) >= 5 && strings.EqualFold(kv[:5], "PATH=") {
			env[i] = newPATH
			return env
		}
	}
	return append(env, newPATH)
}
