package module

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clew/internal/agent"
	"clew/internal/project"
)

// TestLiveSmoke drives ONE module against a REAL repository with the REAL
// claude CLI. It spends money, so it is skipped unless CLEW_LIVE=1.
//
// It deliberately does NOT touch ~/.clew: it parses the spec straight off disk
// and calls the agent adapter directly, so a live run can never write into the
// user's real report store. (It also must NOT isolate $HOME the way the engine
// tests do — claude reads its own credentials from there and a temp HOME fails
// with "Not logged in".)
//
//	CLEW_LIVE=1 CLEW_MODULE=code-conventions CLEW_REPO=/path/to/repo \
//	CLEW_OUT=/tmp/out go test ./internal/module -run TestLiveSmoke -v -timeout 40m
//
// liveTurnLimit is the smoke run's turn budget. In the app the limit is
// global (Settings → Runs) and hitting it parks for a Resume click; a smoke
// run has no park/resume, so it gets generous headroom instead — a live run
// that dies on the ceiling proves nothing about the prompt.
const liveTurnLimit = 100

func TestLiveSmoke(t *testing.T) {
	if os.Getenv("CLEW_LIVE") == "" {
		t.Skip("live agent run; set CLEW_LIVE=1 (spends real money)")
	}
	repo, modID, outDir := os.Getenv("CLEW_REPO"), os.Getenv("CLEW_MODULE"), os.Getenv("CLEW_OUT")
	if repo == "" || modID == "" || outDir == "" {
		t.Fatal("need CLEW_REPO, CLEW_MODULE, CLEW_OUT")
	}

	b, err := os.ReadFile(filepath.Join("specs", modID+".toml"))
	if err != nil {
		t.Fatal(err)
	}
	spec, err := parseSpec(b)
	if err != nil {
		t.Fatal(err)
	}

	sha, err := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	data := PromptData{
		ProjectName: filepath.Base(repo),
		ProjectPath: repo,
		HeadSHA:     strings.TrimSpace(string(sha)),
		Date:        time.Now().Format("2006-01-02"),
		Params:      map[string]string{},
		Refs:        map[string]string{},
		Feeds:       map[string]string{},
	}
	// A prior:<id> feed, formatted exactly as the engine's resolveFeeds does, so
	// the drift modules see the shape they will see in production.
	if pf := os.Getenv("CLEW_PRIOR_FILE"); pf != "" {
		body, rerr := os.ReadFile(pf)
		if rerr != nil {
			t.Fatal(rerr)
		}
		pid, psha := os.Getenv("CLEW_PRIOR_ID"), os.Getenv("CLEW_PRIOR_SHA")
		key := strings.NewReplacer(":", "_", "-", "_").Replace("prior:" + pid)
		data.Feeds[key] = fmt.Sprintf("previous %s run (1 report(s)), generated at commit %s on %s:\n\n### %s (%s)\n\n%s\n",
			pid, psha, time.Now().Format("2006-01-02"), pid, pid, body)
	}
	// Params, from CLEW_PARAMS="topic=src/main.rs,audience=reviewer". Declared
	// params not supplied fall back to their spec default, mirroring
	// resolveParams. A `ref` param resolves to a SHA for Params (what the diff
	// feed consumes) while Refs keeps the human label — the same split the
	// engine makes, so a prompt that displays {{.Refs.from}} shows a tag here
	// too. Without this, a module declaring any param cannot be smoke-tested at
	// all: Render runs with missingkey=error, so {{.Params.x}} is a hard error.
	given := map[string]string{}
	for _, kv := range strings.Split(os.Getenv("CLEW_PARAMS"), ",") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			given[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	for _, p := range spec.Params {
		v, ok := given[p.Name]
		if !ok || v == "" {
			v = p.Default
		}
		if v == "" && p.Required {
			t.Fatalf("module %s requires param %q — pass CLEW_PARAMS=%s=<value>", modID, p.Name, p.Name)
		}
		data.Params[p.Name], data.Refs[p.Name] = v, v
		if p.Type == "ref" && v != "" {
			resolved, rerr := project.ResolveRef(t.Context(), repo, v)
			if rerr != nil {
				t.Fatalf("param %s=%q does not resolve in %s: %v (pass a real ref; @last-report needs a store)", p.Name, v, repo, rerr)
			}
			data.Params[p.Name] = resolved // feeds and git want the commit
		}
	}

	// Feeds, resolved with the SAME project helpers the engine uses, so a live
	// run sees real churn/authorship/gitlog/diff rather than a placeholder.
	// (Feeding "(none)" everywhere would mean hotspots, ownership and
	// contributing could only ever be smoke-tested in their degraded state.)
	// A prior: feed with no CLEW_PRIOR_FILE stays "(none)" on purpose — that is
	// the real no-baseline path the drift modules must handle.
	for _, f := range spec.Feeds {
		key := strings.NewReplacer(":", "_", "-", "_").Replace(f)
		if _, ok := data.Feeds[key]; ok {
			continue // already supplied (CLEW_PRIOR_FILE)
		}
		var (
			val  string
			ferr error
		)
		switch {
		case f == "churn":
			val, ferr = project.Churn(t.Context(), repo, 6)
		case f == "authorship":
			val, ferr = project.Authorship(t.Context(), repo)
		case f == "gitlog":
			val, ferr = project.RecentLog(t.Context(), repo, 30)
		case f == "diff":
			val, ferr = project.Diff(t.Context(), repo, data.Params["from"], data.Params["to"], project.DefaultDiffBytes)
		case strings.HasPrefix(f, "sinceprior:"):
			// Anchored at CLEW_PRIOR_SHA when a synthesized baseline is
			// supplied — the same commit the prior:<id> header names, so the
			// two feeds agree — and the real no-baseline note otherwise,
			// mirroring resolveFeeds.
			if sha := os.Getenv("CLEW_PRIOR_SHA"); sha != "" {
				var d string
				d, ferr = project.Diff(t.Context(), repo, sha, project.WorktreeRef, project.DefaultDiffBytes)
				mid := strings.TrimPrefix(f, "sinceprior:")
				val = fmt.Sprintf("changes since the prior %s run's commit %s (that baseline commit → the working tree):\n\n%s", mid, sha, d)
			} else {
				val = "(no prior " + strings.TrimPrefix(f, "sinceprior:") + " run exists yet — no baseline commit to diff from)"
			}
		default:
			val = "(none)" // prior:<id> with no baseline supplied
		}
		if ferr != nil {
			t.Fatalf("feed %s: %v", f, ferr)
		}
		data.Feeds[key] = val
	}

	prompt, err := Render(spec, data)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("=== %s on %s (prompt %d bytes, turn limit %d, tools %v)",
		modID, filepath.Base(repo), len(prompt), liveTurnLimit, spec.AllowedTools)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	events := make(chan agent.Event, 256)
	drained := make(chan struct{})
	var tools int
	go func() {
		defer close(drained)
		for ev := range events {
			if ev.Type == agent.EventTool {
				tools++
			}
		}
	}()

	start := time.Now()
	res, runErr := agent.ClaudeCode{}.Run(ctx, agent.Request{
		Dir: repo, Prompt: prompt, SystemPrompt: SystemPrompt,
		AllowedTools: spec.AllowedTools, MaxTurns: liveTurnLimit,
	}, events)
	close(events)
	<-drained
	elapsed := time.Since(start)

	if runErr != nil {
		t.Fatalf("agent error after %s ($%.4f): %v", elapsed.Round(time.Second), res.CostUSD, runErr)
	}

	parsed, perr := ParseOutput(spec, res.Text)
	status := "PARSE OK"
	if perr != nil {
		status = "PARSE FAILED: " + perr.Error()
	}
	t.Logf("--- %s | %s | $%.4f | %s | %d tool calls | %d reports | %s",
		modID, filepath.Base(repo), res.CostUSD, elapsed.Round(time.Second), tools, len(parsed), status)

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Always keep the raw output, so a parse failure is still inspectable.
	raw := filepath.Join(outDir, fmt.Sprintf("%s--%s.raw.txt", filepath.Base(repo), modID))
	os.WriteFile(raw, []byte(res.Text), 0o644)
	for _, p := range parsed {
		out := filepath.Join(outDir, fmt.Sprintf("%s--%s%s", filepath.Base(repo), p.Decl.ID, extFor(p.Decl.Kind)))
		if err := os.WriteFile(out, []byte(p.Body), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("    wrote %s (%d bytes, kind=%s)", out, len(p.Body), p.Decl.Kind)
	}
	if perr != nil {
		t.Fatalf("output did not satisfy the module contract: %v", perr)
	}
}

func extFor(k ReportKind) string {
	switch k {
	case KindMermaid:
		return ".mmd"
	case KindJSON:
		return ".json"
	}
	return ".md"
}
