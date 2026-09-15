package run

import (
	"bufio"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"

	"clew/internal/config"
)

// The persistent spend ledger: one JSON line per billed agent attempt,
// appended by recordUsage. It exists because neither existing total answers
// "what has Ariadne cost me?" — the dashboard sums only STORED reports
// (retention prunes their spend with them) and the session total dies at
// quit. The ledger is append-only history. The SESSION cap never consults it
// (that cap reads the engine's live total, which every new process starts at
// zero); the MONTH cap is enforced against its current-month mirror — see
// Engine.SetMonthSpendCap and checkSpend.
//
// Bounds: ~150 bytes per attempt means years of heavy use per megabyte, and
// the file rotates at maxSpendLogBytes (the clew.log pattern), so it holds at
// most two files' worth while rotation succeeds; a rename that fails is logged
// once (rotatePast) and the file keeps growing until one succeeds — appending
// to an oversized ledger beats dropping the line. Totals are loaded from BOTH
// the current file and the one rotated predecessor; history older than that is
// dropped, which is why the loaded totals carry a `since` date — "all-time" is
// honest only as "since the earliest surviving entry", and every display says
// so.
type spendEntry struct {
	At           time.Time `json:"at"`
	Kind         string    `json:"kind"` // "run" | "ask"
	ProjectID    string    `json:"project_id,omitempty"`
	ModuleID     string    `json:"module_id,omitempty"`
	CostUSD      float64   `json:"cost_usd,omitempty"`
	TokensIn     int64     `json:"tokens_in,omitempty"`
	TokensOut    int64     `json:"tokens_out,omitempty"`
	TokensCached int64     `json:"tokens_cached,omitempty"`
	Model        string    `json:"model,omitempty"`
}

const maxSpendLogBytes = 5 << 20 // rotate like clew.log; ~30k attempts per file

func spendLogPath() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "spend.jsonl"), nil
}

// appendSpend writes one entry. Best-effort by contract (the caller logs a
// failure once): losing a ledger line must never fail the run that earned it.
// O_APPEND keeps concurrent writers from interleaving within a line on local
// filesystems, and the engine serializes callers anyway (spendLogMu, which
// also guards rotateWarned — the engine's spendRotateErr).
func appendSpend(entry spendEntry, rotateWarned *bool) error {
	path, err := spendLogPath()
	if err != nil {
		return err
	}
	rotatePast(path, maxSpendLogBytes, rotateWarned, "the spend ledger")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return err
}

// rotatePast renames path to path+".1" once it is larger than cap — the one
// rotation both append-only files (spend.jsonl, runs.jsonl) use. A rename that
// fails does not fail the append: the line is appended to the oversized file,
// which keeps growing until a rotation succeeds, and the failure is logged
// ONCE per process through warned (guarded by the caller's lock — spendLogMu
// or runHistory.logMu), like the append failures. Silent, the bound the file's
// documentation promises would quietly stop holding.
func rotatePast(path string, cap int64, warned *bool, what string) {
	fi, err := os.Stat(path)
	if err != nil || fi.Size() <= cap {
		return
	}
	if rerr := os.Rename(path, path+".1"); rerr != nil && !*warned {
		*warned = true
		log.Printf("clew: could not rotate %s (%v); it keeps growing past %d bytes until a rotation succeeds", what, rerr, cap)
	}
}

// ledgerTotals is what loadSpendLedger recovers at startup and recordUsage
// keeps current: money since the earliest surviving entry, and money in the
// current calendar month (monthKey guards the rollover).
type ledgerTotals struct {
	AllUSD   float64
	MonthUSD float64
	monthKey string // "2026-08"; a recorded entry in a new month resets MonthUSD
	Since    time.Time
}

func monthKey(t time.Time) string { return t.Format("2006-01") }

// loadSpendLedger sums the surviving ledger files (rotated predecessor, then
// current; the order is immaterial — Since is a minimum over both). A
// malformed line is skipped,
// not fatal: the ledger is history, and one damaged record must not erase the
// rest of it from view.
func loadSpendLedger(now time.Time) ledgerTotals {
	path, err := spendLogPath()
	if err != nil {
		return ledgerTotals{monthKey: monthKey(now)}
	}
	t := ledgerTotals{monthKey: monthKey(now)}
	for _, p := range []string{path + ".1", path} {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
		for sc.Scan() {
			var e spendEntry
			if json.Unmarshal(sc.Bytes(), &e) != nil {
				continue
			}
			t.AllUSD += e.CostUSD
			if monthKey(e.At) == t.monthKey {
				t.MonthUSD += e.CostUSD
			}
			if t.Since.IsZero() || e.At.Before(t.Since) {
				t.Since = e.At
			}
		}
		// A scanner error (a corrupt line past the buffer cap) abandons the
		// rest of THIS file. Disclosed like the append path's failure — a
		// silent undercount would present damaged history as complete.
		if err := sc.Err(); err != nil {
			log.Printf("clew: spend ledger %s only partially read (%v); all-time figures will undercount", filepath.Base(p), err)
		}
		f.Close()
	}
	return t
}

// UsageBucket is one aggregate row of the usage report: everything the ledger
// recorded under one key (a month, a module id, a project id, an attempt kind,
// a model). Money and tokens are kept apart so a token-only agent still shows
// its real work while CostUSD honestly stays 0 — "not reported", never "free".
type UsageBucket struct {
	Key          string  `json:"key"`
	Label        string  `json:"label,omitempty"` // filled by the app layer where it can (project names)
	Attempts     int     `json:"attempts"`
	CostUSD      float64 `json:"cost_usd"`
	TokensIn     int64   `json:"tokens_in"`
	TokensOut    int64   `json:"tokens_out"`
	TokensCached int64   `json:"tokens_cached"`
}

// UsageReport is the ledger, aggregated for display (App.UsageReport → the
// Usage dialog). It is derived from the same two files loadSpendLedger reads,
// so it is bounded by the ledger's rotation (two files, each rotated once it
// passes 5MiB) and carries
// the same honesty markers: Since dates the "all-time" claim, Skipped counts
// malformed lines, Partial says a file was abandoned mid-way.
type UsageReport struct {
	Since    string        `json:"since"` // YYYY-MM-DD of the earliest surviving entry; "" when the ledger is empty
	Entries  int           `json:"entries"`
	Skipped  int           `json:"skipped"`
	Partial  bool          `json:"partial"`
	Total    UsageBucket   `json:"total"`
	Months   []UsageBucket `json:"months"`   // newest first, key "2026-08"
	Modules  []UsageBucket `json:"modules"`  // by cost, then tokens; key "" = an attempt with no module (a Q&A ask)
	Projects []UsageBucket `json:"projects"` // key = project id
	Kinds    []UsageBucket `json:"kinds"`    // "run" | "ask"
	Models   []UsageBucket `json:"models"`   // key "" = the agent reported no model
}

// loadSpendReport aggregates the surviving ledger files. Same reading rules as
// loadSpendLedger — a malformed line is counted and skipped, a scanner error
// abandons the rest of that file and is disclosed — so the two can never tell
// different stories about the same file.
func loadSpendReport() UsageReport {
	r := UsageReport{}
	path, err := spendLogPath()
	if err != nil {
		return r
	}
	type agg = map[string]*UsageBucket
	months, modules, projects, kinds, models := agg{}, agg{}, agg{}, agg{}, agg{}
	add := func(a agg, key string, e spendEntry) {
		b := a[key]
		if b == nil {
			b = &UsageBucket{Key: key}
			a[key] = b
		}
		b.Attempts++
		b.CostUSD += e.CostUSD
		b.TokensIn += e.TokensIn
		b.TokensOut += e.TokensOut
		b.TokensCached += e.TokensCached
	}
	var since time.Time
	for _, p := range []string{path + ".1", path} {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
		for sc.Scan() {
			var e spendEntry
			if json.Unmarshal(sc.Bytes(), &e) != nil {
				r.Skipped++
				continue
			}
			r.Entries++
			r.Total.Attempts++
			r.Total.CostUSD += e.CostUSD
			r.Total.TokensIn += e.TokensIn
			r.Total.TokensOut += e.TokensOut
			r.Total.TokensCached += e.TokensCached
			if since.IsZero() || e.At.Before(since) {
				since = e.At
			}
			add(months, monthKey(e.At), e)
			add(modules, e.ModuleID, e)
			add(projects, e.ProjectID, e)
			add(kinds, e.Kind, e)
			add(models, e.Model, e)
		}
		if err := sc.Err(); err != nil {
			r.Partial = true
			log.Printf("clew: spend ledger %s only partially read (%v); the usage report will undercount", filepath.Base(p), err)
		}
		f.Close()
	}
	if !since.IsZero() {
		r.Since = since.Format("2006-01-02")
	}
	r.Total.Key = "total"
	// Months newest first; everything else by what it cost, then by the work
	// it did (a token-only agent's buckets still order meaningfully), then key.
	r.Months = collect(months, func(a, b *UsageBucket) bool { return a.Key > b.Key })
	bySpend := func(a, b *UsageBucket) bool {
		if a.CostUSD != b.CostUSD {
			return a.CostUSD > b.CostUSD
		}
		ta, tb := a.TokensIn+a.TokensOut+a.TokensCached, b.TokensIn+b.TokensOut+b.TokensCached
		if ta != tb {
			return ta > tb
		}
		return a.Key < b.Key
	}
	r.Modules = collect(modules, bySpend)
	r.Projects = collect(projects, bySpend)
	r.Kinds = collect(kinds, bySpend)
	r.Models = collect(models, bySpend)
	return r
}

func collect(m map[string]*UsageBucket, less func(a, b *UsageBucket) bool) []UsageBucket {
	out := make([]UsageBucket, 0, len(m))
	for _, b := range m {
		out = append(out, *b)
	}
	sort.Slice(out, func(i, j int) bool { return less(&out[i], &out[j]) })
	return out
}

// ClearSpendLedger deletes the persistent ledger — both files — and resets the
// in-memory mirror, so the Usage dialog, the "this month" figure AND the monthly
// cap all start from zero. It is the user's explicit request (behind a
// confirmation naming what is lost), which is why the mirror is reset too:
// leaving the cap counting a total whose evidence was just deleted would be
// a bound against a number nobody can see. The session total is untouched —
// it is not ledger data, and the activity bar's Reset is its own control.
//
// Taken under spendLogMu so an in-flight append cannot land between the two
// removals and survive as a one-line "history".
func (e *Engine) ClearSpendLedger() error {
	path, err := spendLogPath()
	if err != nil {
		return err
	}
	e.spendLogMu.Lock()
	defer e.spendLogMu.Unlock()
	for _, p := range []string{path, path + ".1"} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	e.spendRotateErr = false // under spendLogMu; a fresh file is far from the cap
	e.mu.Lock()
	e.ledger = ledgerTotals{monthKey: monthKey(time.Now())}
	e.spendLogErr = false // a fresh file may well be writable again
	e.mu.Unlock()
	return nil
}
