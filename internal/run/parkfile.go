package run

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"clew/internal/atomicfile"
	"clew/internal/config"
	"clew/internal/module"
	"clew/internal/report"
)

// parkedRecord is everything a parked run needs to be resumable AFTER an app
// relaunch: the CLI persists the agent session itself, so this is the run's
// half — identity, the commit stamp it must still match, the resolved params
// the save tail stamps subjects from (persisted RESOLVED, not re-resolved: a
// later re-resolution of @last-report could pick a report saved since, quietly
// changing the run's identity), and the usage the dead attempts already
// billed, so the eventual artifact's cost figures do not understate.
type parkedRecord struct {
	RunID     string `json:"run_id"`
	ProjectID string `json:"project_id"`
	ModuleID  string `json:"module_id"`
	SessionID string `json:"session_id"`
	// Agent is the adapter id the parking run executed under. A session id
	// means nothing to any OTHER adapter, so a restored resume must use this
	// one — resuming under the current default (live-settable in Settings)
	// would destroy the record on a doomed invocation whenever the default changed
	// between quit and relaunch (codex cannot resume a claude session).
	Agent  string `json:"agent,omitempty"`
	Budget int    `json:"budget"`
	SHA    string `json:"sha"`
	// Origin is the spec LAYER the parked run's prompt came from, so a resume
	// after a relaunch can tell "this module was repo-supplied all along" (it
	// parks and resumes like every other — docs/invariants/02) from "a repo
	// spec appeared UNDER a parked builtin/global run while it waited" — the
	// one case a restored resume refuses, since continuation turns would go to
	// a prompt of a different trust class than the one that earned the park.
	Origin        module.OriginLayer `json:"origin,omitempty"`
	StartDirty    bool               `json:"start_dirty"`
	Params        map[string]string  `json:"params,omitempty"`
	Refs          map[string]string  `json:"refs,omitempty"`
	BaselineRunID string             `json:"baseline_run_id,omitempty"`
	Usage         report.Usage       `json:"usage"`
	// Retried records that the run has spent its one validation retry
	// (execute's retry-once) before it parked, so a continuation after a
	// relaunch does not grant a second one: "exactly one retry per run" holds
	// across attempt, park and relaunch alike.
	Retried  bool      `json:"retried,omitempty"`
	ParkedAt time.Time `json:"parked_at"`
}

func parkFilePath() (string, error) {
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "parked.json"), nil
}

// loadParkedFile reads the parked-run records. A file that fails to parse is
// moved aside to parked.json.invalid and an empty set returned — the same
// posture config.json and projects.json take: a hand-edited or damaged file
// must not brick startup, and the moved-aside copy preserves the evidence.
func loadParkedFile() ([]parkedRecord, error) {
	path, err := parkFilePath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var recs []parkedRecord
	if err := json.Unmarshal(b, &recs); err != nil {
		if _, rerr := atomicfile.SetAside(path); rerr != nil {
			return nil, fmt.Errorf("parked.json is invalid (%v) and could not be moved aside: %w", err, rerr)
		}
		log.Printf("clew: parked.json is invalid (%v); moved aside as parked.json.invalid (timestamped when one already exists), continuing with no parked runs", err)
		return nil, nil
	}
	return recs, nil
}

// writeParkedFile persists the parked set — atomically (a crash mid-write must
// not corrupt the records of runs this file exists to save) and 0600 like
// every file under ~/.clew: params can carry file paths and topic strings.
func writeParkedFile(recs []parkedRecord) error {
	path, err := parkFilePath()
	if err != nil {
		return err
	}
	if len(recs) == 0 {
		// An empty set is an absent file, not "[]": SweepTempFiles and the
		// reset story ("delete ~/.clew") both read cleaner with no residue.
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	b, err := json.MarshalIndent(recs, "", " ")
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(path, b, 0o600)
}
