package run

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"clew/internal/module"
	"clew/internal/project"
)

// prepared is everything a run has assembled by the time an agent would be
// spawned: the resolved params and their labels, the feeds, and the rendered
// prompt. One function produces it for the real run (execute) and for the dry
// run (DryRun), so what the dry run shows is by construction what the run
// would send — a second, "preview" assembly path is how the two drift.
type prepared struct {
	Params        map[string]string
	Refs          map[string]string
	Feeds         map[string]string
	Prompt        string
	BaselineRunID string
}

// preparePrompt resolves params and feeds and renders the prompt for spec at
// sha. Every bound it applies is the run's own (invariant 08): feeds are cut
// at ingest, Render refuses an amplified prompt, and ctx cancellation is
// honoured inside the git helpers. It bills nothing.
func (e *Engine) preparePrompt(ctx context.Context, proj project.Project, spec *module.Spec, sha string, raw map[string]string) (prepared, error) {
	// The reserved `baseline` run option, captured from the RAW params before
	// resolveParams narrows them to the spec's declarations. It pins the
	// prior:/sinceprior: feeds to a SPECIFIC stored run of their source module
	// instead of the newest one — an engine capability every baseline-consuming
	// module gets, not a spec param (parseSpec reserves the name). On a module
	// with no baseline feed it is refused, before any billing: silently
	// ignoring an explicit "measure from THIS run" would answer a different
	// question than the one asked.
	baselineRunID := strings.TrimSpace(raw["baseline"])
	if baselineRunID != "" && baselineSource(spec) == "" {
		return prepared{}, fmt.Errorf("module %s has no prior:/sinceprior: feed — the baseline option does not apply to it", spec.ID)
	}
	params, refs, err := e.resolveParams(ctx, proj, spec, raw)
	if err != nil {
		return prepared{}, err
	}
	feeds, err := e.resolveFeeds(ctx, proj, spec, params, baselineRunID)
	if err != nil {
		return prepared{}, err
	}
	prompt, err := module.Render(spec, module.PromptData{
		ProjectName: proj.Name, ProjectPath: proj.Path, HeadSHA: sha,
		Date: time.Now().Format("2006-01-02"), Params: params, Refs: refs, Feeds: feeds,
	})
	if err != nil {
		return prepared{}, err
	}
	return prepared{Params: params, Refs: refs, Feeds: feeds, Prompt: prompt, BaselineRunID: baselineRunID}, nil
}

// DryRunFeed is one feed as the dry run saw it: its template key and how many
// bytes it contributes to the prompt. A cut feed carries its own in-band note
// (invariant 08), which the prompt text shows; the byte count is the fact a
// reader can compare against the cap.
type DryRunFeed struct {
	Name  string `json:"name"`
	Bytes int    `json:"bytes"`
}

// DryRun is what a run WOULD send, assembled without spawning an agent: the
// resolved inputs, the feeds and their sizes, and the exact prompt. It exists
// so a module — a custom one above all — can be checked before money is
// spent, and so the size of what the agent will read is a number rather than
// a surprise. Nothing here is a report and nothing is stored.
type DryRun struct {
	ModuleID   string `json:"module_id"`
	Title      string `json:"title"`
	SpecOrigin string `json:"spec_origin,omitempty"`
	HeadSHA    string `json:"head_sha"`
	// Dirty mirrors the run's disclosure: the agent would read the WORKING
	// tree, and this says whether it was confirmed clean at assembly time.
	Dirty bool `json:"dirty"`
	// Agent and Model are what the run would use right now: the default (or
	// the reserved `agent` option) and that agent's pinned model ("" = the
	// CLI's default).
	Agent    string            `json:"agent"`
	Model    string            `json:"model,omitempty"`
	Tools    []string          `json:"tools"`
	MaxTurns int               `json:"max_turns"`
	Params   map[string]string `json:"params"`
	Refs     map[string]string `json:"refs"`
	Feeds    []DryRunFeed      `json:"feeds"`
	// Reports the spec declares, as "id (kind)".
	Reports      []string `json:"reports"`
	SystemPrompt string   `json:"system_prompt"`
	Prompt       string   `json:"prompt"`
	PromptBytes  int      `json:"prompt_bytes"`
	// ElapsedMS is how long the assembly took — the git work a real run would
	// do before its agent starts.
	ElapsedMS int64 `json:"elapsed_ms"`
}

// DryRun assembles the prompt a run of moduleID would send and stops there:
// no agent, no billing, no report, no queue slot. It runs under the caller's
// ctx (the App bounds it) rather than the run timeout, and outside the
// semaphore — the work is the same bounded git work resolveFeeds does for a
// run, and holding a paid slot for a preview would be the wrong trade.
func (e *Engine) DryRun(ctx context.Context, projectID, moduleID string, raw map[string]string) (DryRun, error) {
	started := time.Now()
	proj, err := e.projects.Get(projectID)
	if err != nil {
		return DryRun{}, err
	}
	spec, err := e.modules.GetFor(proj.Path, moduleID)
	if err != nil {
		return DryRun{}, err
	}
	// Same agent choice a run makes (Enqueue): the reserved `agent` option,
	// else the default. Availability is not required — the point is to look
	// before anything runs.
	_, agentID, _ := e.currentAgent()
	if want := strings.TrimSpace(raw["agent"]); want != "" {
		// e.agents is immutable after NewEngine (see SetAgentModel), so no lock.
		if _, known := e.agents[want]; !known {
			return DryRun{}, fmt.Errorf("agent %q is not registered in this build", want)
		}
		agentID = want
	}
	sha, err := project.HeadSHA(ctx, proj.Path)
	if err != nil {
		return DryRun{}, err
	}
	dirty, derr := project.Dirty(ctx, proj.Path)
	if derr != nil {
		if ctx.Err() != nil {
			return DryRun{}, ctx.Err()
		}
		dirty = true // "could not tell" must not read as clean — the run's own rule
		log.Printf("clew: dry run of %s: could not determine whether %s has uncommitted changes (%v)", spec.ID, proj.Name, derr)
	}
	prep, err := e.preparePrompt(ctx, proj, spec, sha, raw)
	if err != nil {
		return DryRun{}, err
	}
	feeds := make([]DryRunFeed, 0, len(prep.Feeds))
	for name, body := range prep.Feeds {
		feeds = append(feeds, DryRunFeed{Name: name, Bytes: len(body)})
	}
	sort.Slice(feeds, func(i, j int) bool { return feeds[i].Name < feeds[j].Name })
	tools := spec.AllowedTools
	if len(tools) == 0 {
		// The adapters' own fallback (agent.ReadOnlyFloor, pinned equal to this
		// list by TestReadOnlyFloorIsOneList); stated here so the preview names
		// the real tool set, not an empty list.
		tools = module.ReadOnlyTools
	}
	var reports []string
	if len(spec.Reports) > 0 {
		for _, r := range spec.Reports {
			reports = append(reports, fmt.Sprintf("%s (%s)", r.ID, r.Kind))
		}
	} else {
		reports = []string{fmt.Sprintf("%s (%s)", spec.ID, spec.Kind)}
	}
	return DryRun{
		ModuleID: spec.ID, Title: spec.Name, SpecOrigin: string(spec.Origin),
		HeadSHA: sha, Dirty: dirty,
		Agent: agentID, Model: e.AgentModel(agentID),
		Tools: tools, MaxTurns: e.turnsFor(),
		Params: prep.Params, Refs: prep.Refs, Feeds: feeds, Reports: reports,
		SystemPrompt: module.SystemPrompt, Prompt: prep.Prompt, PromptBytes: len(prep.Prompt),
		ElapsedMS: time.Since(started).Milliseconds(),
	}, nil
}
