package module

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"clew/internal/config"
)

// Check is the validation result for ONE custom module file — a ~/.clew/modules
// (global) or <project>/.clew/modules (project) TOML. It answers the question
// the loader cannot: a malformed custom spec is skipped at load with only a log
// line, so its author sees no card and no error. This runs the SAME steps the
// loader and the engine would — the bounded read, parseSpec, and a render of
// the prompt against placeholder data with missingkey=error (what specs_test
// does for built-ins) — and reports them instead of logging them.
//
// Problems are what makes the loader skip the file; Notes are true facts about
// a file that loads fine but may not do what its author expects (it shadows a
// module, its tools are clamped, it declares no category). The two are kept
// apart so a clean file with notes still reads as OK.
type Check struct {
	File     string      `json:"file"`
	Layer    OriginLayer `json:"layer"`
	ID       string      `json:"id"`   // "" when the file does not parse
	Name     string      `json:"name"` // ""  when the file does not parse
	OK       bool        `json:"ok"`
	Problems []string    `json:"problems"`
	Notes    []string    `json:"notes"`
}

// feedKeyReplacer maps a feed name to its template key (the contract in
// docs/invariants/07): `prior:architecture` → `prior_architecture`.
var feedKeyReplacer = strings.NewReplacer(":", "_", "-", "_")

// CheckedFiles is the set of paths CheckCustom would report for projectDir —
// the allow-list App.OpenModuleFile opens from, so a path from the webview can
// only ever open a file the dialog itself listed. It re-runs the full check
// (every render included) per click on purpose: the set is bounded by
// maxProjectSpecs plus the global files, and deriving it from anything but the
// check itself is how the two would drift. Only REGULAR files are listed: the
// check also reports directory rows (an unavailable ~/.clew/modules, a refused
// <project>/.clew/modules), which are facts about a directory, not files to
// open — and a symlinked entry is left out the way the project loader leaves
// it unread (readProjectSpec).
func (r *Registry) CheckedFiles(projectDir string) map[string]bool {
	out := map[string]bool{}
	for _, c := range r.CheckCustom(projectDir) {
		if fi, err := os.Lstat(c.File); err == nil && fi.Mode().IsRegular() {
			out[c.File] = true
		}
	}
	return out
}

// CheckCustom validates every custom module file visible to a project: the
// global overlay always, plus <projectDir>/.clew/modules when projectDir is set.
// Files are returned in the order the loader reads them (global first, then
// project, each by name). Never nil, so an empty result serialises as [].
func (r *Registry) CheckCustom(projectDir string) []Check {
	out := []Check{}
	if root, err := config.Dir(); err != nil {
		// Load skips the global overlay in this state and logs; the dialog
		// must say so too, or it reads as "no global modules".
		out = append(out, Check{
			File: "~/.clew/modules", Layer: OriginGlobal,
			Problems: []string{"the global module directory is unavailable: " + err.Error() + " — the loader skips it too"},
			Notes:    []string{},
		})
	} else {
		files, _ := filepath.Glob(filepath.Join(root, "modules", "*.toml"))
		sort.Strings(files)
		out = append(out, r.checkLayer(files, OriginGlobal, os.ReadFile)...)
	}
	if projectDir != "" {
		// The loader's own containment (projectModulesDir): a .clew/modules
		// that resolves outside the repository is refused whole, so the
		// checker must not read it either — it would validate files the
		// loader never loads and report them as loading.
		modDir, derr := projectModulesDir(projectDir)
		if derr != nil {
			// The escape is the refusal with a reason to state; any other
			// failure (a directory this user cannot search, a broken link)
			// is reported as the error it is.
			why := "the loader skips this directory: " + derr.Error()
			if errors.Is(derr, ErrModulesDirEscapes) {
				why += " — a committed symlink must not make the app read TOML from outside the repository"
			}
			return append(out, Check{
				File: filepath.Join(projectDir, ".clew", "modules"), Layer: OriginProject,
				Problems: []string{why},
				Notes:    []string{},
			})
		}
		if modDir == "" {
			return out
		}
		files, _ := filepath.Glob(filepath.Join(modDir, "*.toml"))
		sort.Strings(files)
		// Mirror loadProjectSpecs' cap exactly: the files it would drop are
		// reported as dropped rather than validated as if they loaded.
		var dropped []string
		if len(files) > maxProjectSpecs {
			files, dropped = files[:maxProjectSpecs], files[maxProjectSpecs:]
		}
		out = append(out, r.checkLayer(files, OriginProject, readProjectSpec)...)
		for _, f := range dropped {
			out = append(out, Check{File: f, Layer: OriginProject, Problems: []string{
				fmt.Sprintf("beyond the %d-file cap on repo modules — the loader skips it (files are taken by name)", maxProjectSpecs),
			}, Notes: []string{}})
		}
	}
	return out
}

// checkLayer validates one layer's files with the read function that layer's
// loader uses (Load reads global files whole; loadProjectSpecs reads project
// files through the 64KB cap), so a verdict here matches what the loader does.
// Duplicate ids within a layer are flagged: the loader keeps whichever file
// sorts last, silently. An id that is a CASE-variant of an earlier file's in
// the layer, or of a base-layer id (built-in or global), is a Problem naming
// the colliding id — the loaders refuse it (caseVariant), with only a log line.
func (r *Registry) checkLayer(files []string, layer OriginLayer, read func(string) ([]byte, error)) []Check {
	out := make([]Check, 0, len(files))
	// Keyed case-folded so one lookup answers both "same id" and "same id up
	// to case"; the value keeps the id as declared, for the message.
	type first struct{ id, file string }
	firstByFold := map[string]first{}
	// The base layer as the loader sees it, taken once, outside any per-file
	// work (checkFile must not run under the registry lock).
	base := r.baseSnapshot()
	for _, f := range files {
		c := r.checkFile(f, layer, read)
		if c.ID != "" {
			fold := strings.ToLower(c.ID)
			flagged := false
			if prev, dup := firstByFold[fold]; dup {
				if prev.id == c.ID {
					c.Problems = append(c.Problems, fmt.Sprintf("duplicate id %q — also declared by %s; the loader keeps only the last file by name", c.ID, filepath.Base(prev.file)))
				} else {
					c.Problems = append(c.Problems, fmt.Sprintf("id %q differs only in case from %q in %s — on a case-insensitive filesystem both would store reports in one directory; the loader skips this file (files are taken by name)", c.ID, prev.id, filepath.Base(prev.file)))
					flagged = true
				}
				c.OK = false
			} else {
				firstByFold[fold] = first{c.ID, f}
			}
			// A same-layer variant that also loaded is in base too; one
			// message for one collision.
			if other := caseVariant(c.ID, base); other != "" && !flagged {
				c.Problems = append(c.Problems, errCaseVariant(c.ID, base[other].Origin, other).Error()+" — the loader skips this file")
				c.OK = false
			}
		}
		out = append(out, c)
	}
	return out
}

func (r *Registry) checkFile(path string, layer OriginLayer, read func(string) ([]byte, error)) Check {
	c := Check{File: path, Layer: layer, Problems: []string{}, Notes: []string{}}
	b, err := read(path)
	if err != nil {
		c.Problems = append(c.Problems, "cannot be read: "+err.Error())
		return c
	}
	s, err := parseSpec(b)
	if err != nil {
		c.Problems = append(c.Problems, "does not parse: "+err.Error())
		return c
	}
	c.ID, c.Name = s.ID, s.Name

	// The engine renders with missingkey=error, so a prompt naming a param or
	// feed the spec does not declare fails only at run time — after the user
	// clicked Generate. Catch it here with the same placeholder data
	// specs_test uses for built-ins.
	data := PromptData{
		ProjectName: "demo", ProjectPath: "/tmp/demo",
		HeadSHA: "abc1234", Date: "2026-01-01",
		Params: map[string]string{}, Refs: map[string]string{}, Feeds: map[string]string{},
	}
	for _, p := range s.Params {
		data.Params[p.Name], data.Refs[p.Name] = "x", "x"
	}
	for _, f := range s.Feeds {
		data.Feeds[feedKeyReplacer.Replace(f)] = "x"
	}
	if _, err := Render(s, data); err != nil {
		// Render's own text names the cause — an undeclared param or feed
		// (missingkey), or the prompt's output bound — rather than a fixed
		// suffix that assumed the first.
		c.Problems = append(c.Problems, "prompt does not render: "+err.Error())
	}

	// Notes: facts about a file that loads. Shadowing is the one that matters
	// most (docs/invariants/01): overriding is a feature, but the author should
	// know their file will carry a provenance badge and, for a repo module,
	// a confirmation before it runs.
	// baseSpec takes the registry's read lock itself. Taking it here as well
	// was a recursive RLock: with a Reload (a writer) queued between the two,
	// the writer waited on this goroutine's outer lock, this goroutine waited on
	// the writer, and every later ListFor queued behind both — the app froze.
	base, known := r.baseSpec(s.ID)
	switch {
	case known && base.Origin != layer:
		// A project file over a built-in or global module.
		c.Notes = append(c.Notes, fmt.Sprintf("replaces the %s module %q (%s) — its card carries a provenance badge, and a repo module asks before it runs", base.Origin, base.Name, base.ID))
	case known && base.Origin == layer && base.Overrides != "":
		// A global file that the registry already merged over a built-in.
		c.Notes = append(c.Notes, fmt.Sprintf("replaces the %s module %q — its card carries a provenance badge", base.Overrides, base.ID))
	}
	if layer == OriginProject && !isSubset(s.AllowedTools, ReadOnlyTools) {
		c.Notes = append(c.Notes, "allowed_tools is ignored for repo-supplied modules: the run is clamped to Read, Grep, Glob (docs/invariants/02)")
	}
	if !s.Enabled {
		// `enabled` defaults to FALSE, and the loader says nothing: the card
		// lands in the sidebar's Hidden section, where an author who omitted
		// the key never thinks to look.
		c.Notes = append(c.Notes, `enabled is not true — the card lands in the sidebar's Hidden section (set enabled = true, or show it with the eye toggle)`)
	}
	if s.Name == s.ID {
		// applyDefaults filled an empty name with the id; an author who chose
		// the id as the name gets the same note, harmlessly.
		c.Notes = append(c.Notes, "no name — the card and the default report title show the id")
	}
	if s.Category == "" {
		c.Notes = append(c.Notes, `no category — the sidebar lists it under "Other"`)
	}
	if s.Weight == 0 {
		c.Notes = append(c.Notes, "no weight — sorted after the weighted modules in its category")
	}
	c.OK = len(c.Problems) == 0
	return c
}

func isSubset(got, allowed []string) bool {
	ok := map[string]bool{}
	for _, a := range allowed {
		ok[a] = true
	}
	for _, g := range got {
		if !ok[g] {
			return false
		}
	}
	return true
}
