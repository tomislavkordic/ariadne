package run

import (
	"bufio"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"clew/internal/config"
	"clew/internal/textutil"
)

// RunRecord is one line of the run history: one JSON line per run that reached
// a terminal event, in ~/.clew/runs.jsonl. It exists because a run that FAILS leaves nothing else
// behind — no report, and an activity-log line that dies with the process —
// so "what happened to the overview run last night" had no answer. The spend
// ledger is the wrong place: it records billed attempts, skips ones that
// consumed nothing, and knows nothing about outcomes.
//
// Recorded at the EMIT BOUNDARY (the wrapper NewEngine puts around Emit, see
// runHistory.observe) rather than at the ~20 sites that emit run:done or
// run:error: every terminal event — the panic path included — passes through
// that one function, so a new emit site is recorded by existing. Same shape
// as the spend ledger: append-only, 0600, rotated once past maxRunLogBytes
// (a rotation that fails is logged once and the file keeps growing until one
// succeeds), best-effort (a failed append is logged once; it never fails the
// run).
type RunRecord struct {
	RunID     string `json:"run_id"`
	ProjectID string `json:"project_id"`
	ModuleID  string `json:"module_id"`
	Agent     string `json:"agent,omitempty"`
	Model     string `json:"model,omitempty"`
	// Outcome: "done" | "failed" | "canceled" | "timed_out". Derived from the
	// terminal event and terminalError's wording — the engine's own words for
	// a cancel and a deadline, so the classification cannot drift from what
	// the UI showed at the time.
	Outcome    string    `json:"outcome"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	// DurationMS is AGENT time when the run produced reports (the engine's
	// usage figure, which excludes parked time). WallMS is run:started to the
	// terminal event in THIS process — after the queue, so it includes parked
	// time but not waiting for a slot; for a park restored after a relaunch it
	// spans only the continuation, since the first start happened in a
	// process this one never saw. Both are kept because a failed run has no
	// usage figure to report.
	DurationMS   int64    `json:"duration_ms,omitempty"`
	WallMS       int64    `json:"wall_ms,omitempty"`
	CostUSD      float64  `json:"cost_usd,omitempty"`
	TokensIn     int64    `json:"tokens_in,omitempty"`
	TokensOut    int64    `json:"tokens_out,omitempty"`
	TokensCached int64    `json:"tokens_cached,omitempty"`
	Reports      []string `json:"reports,omitempty"` // saved report ids (report.Meta.ID)
	Error        string   `json:"error,omitempty"`   // clipped to maxRunErrorBytes
}

const (
	maxRunLogBytes   = 5 << 20 // rotate like clew.log and spend.jsonl
	maxRunErrorBytes = 600     // an error is a headline here; the log has the rest
	maxRunHistory    = 2000    // RunHistory's hard ceiling on returned records
)

// runHistory turns the run:* event stream into RunRecords and owns everything
// the run log needs: the start times of runs in flight (everything else is
// derived from the terminal event's Status), the lock that serialises
// rotate+append, and the parse cache RunHistory answers from. One value per
// Engine (Engine.history), like every other piece of engine state — package
// globals would make two engines in one process (the restart tests build a
// second one over the same HOME) share a cache keyed on files they both write.
type runHistory struct {
	mu       sync.Mutex
	starts   map[string]time.Time
	warned   bool // the append failure, logged once
	panicked bool // an observer panic, logged once (see observe)

	// logMu serialises rotate+append: observe releases h.mu before appendRun,
	// so two terminal events in the same instant past the cap could otherwise
	// both rename runs.jsonl → runs.jsonl.1, the second replacing the 5 MB
	// file the first had just rotated with a one-line one. (appendSpend is
	// safe because it runs under spendLogMu.) rotateWarned is guarded by it.
	logMu        sync.Mutex
	rotateWarned bool

	cache historyCache
}

func newRunHistory() *runHistory { return &runHistory{starts: map[string]time.Time{}} }

// observe is called for EVERY emitted event, BEFORE the UI's Emit. It carries
// its own recover: the emit wrapper's recover would contain a panic here too,
// but the wrapper calls Emit AFTER observe, so a panic escaping this function
// would swallow the run's terminal event — the UI would show a run that never
// ends over a report that exists. Contained here, a history bug costs at most
// one record and one log line, never the event. The lock-holding steps are
// helpers with deferred unlocks, so a panic under h.mu cannot leave it held
// and wedge every later observe.
func (h *runHistory) observe(name string, data any) {
	defer func() {
		if r := recover(); r != nil {
			h.mu.Lock()
			first := !h.panicked
			h.panicked = true
			h.mu.Unlock()
			if first {
				log.Printf("clew: run history: recording %s panicked (%v); later panics are not repeated\n%s", name, r, debug.Stack())
			}
		}
	}()
	switch name {
	case "run:started", "run:done", "run:error":
	default:
		return
	}
	st, ok := data.(Status)
	if !ok || st.RunID == "" {
		return
	}
	now := time.Now()
	if name == "run:started" {
		h.noteStart(st.RunID, now)
		return
	}
	start, seen := h.takeStart(st.RunID)

	rec := RunRecord{
		RunID: st.RunID, ProjectID: st.ProjectID, ModuleID: st.ModuleID, Agent: st.Agent,
		FinishedAt: now,
	}
	if seen {
		rec.StartedAt = start
		rec.WallMS = now.Sub(start).Milliseconds()
	} else {
		// Canceled while still queued: never started, so no wall time.
		rec.StartedAt = now
	}
	if name == "run:done" {
		rec.Outcome = "done"
		for _, m := range st.Reports {
			rec.Reports = append(rec.Reports, m.ID)
			rec.CostUSD += m.CostUSD
			rec.TokensIn += m.TokensIn
			rec.TokensOut += m.TokensOut
			rec.TokensCached += m.TokensCached
			// Duration and model are per RUN and repeated on each report
			// (totalUsage groups duration by run_id for the same reason).
			if m.DurationMS > rec.DurationMS {
				rec.DurationMS = m.DurationMS
			}
			if rec.Model == "" {
				rec.Model = m.Model
			}
		}
	} else {
		rec.Outcome = classifyOutcome(st.Error)
		rec.Error = clipError(st.Error)
	}
	if err := h.appendRun(rec); err != nil {
		h.mu.Lock()
		first := !h.warned
		h.warned = true
		h.mu.Unlock()
		if first {
			log.Printf("clew: run history: could not append to runs.jsonl (%v); later failures are not repeated", err)
		}
	}
}

// noteStart records a run's first run:started. A park restored after a
// relaunch emits run:started again when it resumes (a live resume emits
// run:resumed, which observe ignores); the FIRST start is kept so the wall
// clock spans the whole run.
func (h *runHistory) noteStart(runID string, at time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, seen := h.starts[runID]; !seen {
		h.starts[runID] = at
	}
}

// takeStart removes and returns a run's recorded start; seen is false for a
// run canceled while still queued, which never started.
func (h *runHistory) takeStart(runID string) (start time.Time, seen bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	start, seen = h.starts[runID]
	delete(h.starts, runID)
	return start, seen
}

// classifyOutcome reads terminalError's own wording (see engine.go): it is
// the one place a cancel and a deadline are phrased, so matching it here
// keeps the record agreeing with what the UI said when the run ended.
// Every cancel path — the restored-park drop in Engine.Cancel included — uses
// the one word, so equality is the right match here and in the frontend.
func classifyOutcome(errText string) string {
	switch {
	case errText == "canceled":
		return "canceled"
	case strings.HasPrefix(errText, "timed out"):
		return "timed_out"
	default:
		return "failed"
	}
}

// clipError bounds the recorded error. textutil.Clip, not a byte slice: the
// engine's own messages carry em dashes and curly quotes, and a slice landing
// inside one put a stray U+FFFD into the Run history dialog.
func clipError(s string) string { return textutil.Clip(s, maxRunErrorBytes) }

func runLogPath() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "runs.jsonl"), nil
}

// appendRun mirrors appendSpend: O_APPEND, 0600, rotate-once past the cap,
// under logMu (see the field).
func (h *runHistory) appendRun(rec RunRecord) error {
	h.logMu.Lock()
	defer h.logMu.Unlock()
	path, err := runLogPath()
	if err != nil {
		return err
	}
	rotatePast(path, maxRunLogBytes, &h.rotateWarned, "the run history")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return err
}

// RunHistory is what the Run history dialog shows: the newest records first,
// with the same honesty markers the usage report carries — Skipped counts
// malformed lines, Partial says a file was abandoned mid-way — so damaged
// history never presents itself as complete.
type RunHistory struct {
	Records []RunRecord `json:"records"`
	Skipped int         `json:"skipped"`
	Partial bool        `json:"partial"`
}

// historyCache holds the last parse of the two history files, keyed on their
// size and mtime. The frontend re-reads the history on EVERY project refresh
// (after each run:done, run:error and HEAD move) to keep the card's failure
// marker current, and a full parse of up to two 5 MB files per refresh is
// work that grows with use for an answer that changed only if a file did.
// The key is what appendRun changes: a size (append) or a name (rotation).
// Lives on runHistory (one per Engine), not at package level.
type historyCache struct {
	mu      sync.Mutex
	key     string
	records []RunRecord // every record of both files, newest first
	skipped int
	partial bool
}

// historyKey fingerprints both history files; "" when neither exists.
func historyKey(path string) string {
	var b strings.Builder
	for _, p := range []string{path + ".1", path} {
		if fi, err := os.Stat(p); err == nil {
			b.WriteString(p)
			b.WriteString(":")
			b.WriteString(strconv.FormatInt(fi.Size(), 10))
			b.WriteString(":")
			b.WriteString(strconv.FormatInt(fi.ModTime().UnixNano(), 10))
			b.WriteString(";")
		}
	}
	return b.String()
}

// RunHistory returns the recorded runs, newest first, for one project (or all
// when projectID is ""), at most limit (clamped to maxRunHistory). Reads both
// surviving files the way loadSpendLedger does; history older than the
// rotated predecessor is gone, which is the file's documented bound. The
// parse is cached until either file changes (e.history.cache, set by
// NewEngine); the per-project filter and the limit apply to the cached list
// per call.
func (e *Engine) RunHistory(projectID string, limit int) RunHistory {
	if limit <= 0 || limit > maxRunHistory {
		limit = maxRunHistory
	}
	out := RunHistory{Records: []RunRecord{}}
	path, err := runLogPath()
	if err != nil {
		return out
	}
	key := historyKey(path)
	histCache := &e.history.cache
	histCache.mu.Lock()
	defer histCache.mu.Unlock()
	if key == "" || key != histCache.key {
		histCache.key, histCache.records, histCache.skipped, histCache.partial = key, nil, 0, false
		for _, p := range []string{path + ".1", path} {
			f, err := os.Open(p)
			if err != nil {
				continue
			}
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
			for sc.Scan() {
				var r RunRecord
				if json.Unmarshal(sc.Bytes(), &r) != nil || r.RunID == "" {
					histCache.skipped++
					continue
				}
				histCache.records = append(histCache.records, r)
			}
			if err := sc.Err(); err != nil {
				histCache.partial = true
				log.Printf("clew: run history %s only partially read (%v)", filepath.Base(p), err)
			}
			f.Close()
		}
		// Newest first, stable: records are appended in finish order, so the
		// FinishedAt sort only matters across the rotation boundary.
		sort.SliceStable(histCache.records, func(i, j int) bool {
			return histCache.records[i].FinishedAt.After(histCache.records[j].FinishedAt)
		})
	}
	out.Skipped, out.Partial = histCache.skipped, histCache.partial
	for _, r := range histCache.records {
		if projectID != "" && r.ProjectID != projectID {
			continue
		}
		out.Records = append(out.Records, r)
		if len(out.Records) == limit {
			break
		}
	}
	return out
}
