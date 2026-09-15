package main

import (
	"fmt"
	"time"

	"clew/internal/report"
	"clew/internal/run"
)

// maxReviewNoteBytes bounds a report annotation. The Q&A sidecar refuses
// payloads past maxQABytes; the review sidecar had no bound at all, and
// ListReviews reads every one of them on each refresh. 64 KB is a long note.
const maxReviewNoteBytes = 64 << 10

// AskReport starts a read-only, report-grounded follow-up question and
// returns an ask ID; the answer streams back via ask:* events. Cancel with
// CancelRun (asks share the run cancel registry). history is the thread's
// earlier exchanges, supplied by the frontend (which owns the stored thread
// format) so the answer can resolve back-references; nil for a first question.
func (a *App) AskReport(projectID, reportID, question string, history []run.QATurn) (string, error) {
	return a.engine.Ask(projectID, reportID, question, history)
}

// AskProject starts a codebase-wide question grounded in all of the project's
// reports plus the read-only repo; the answer streams back via ask:* events with
// an empty report_id (the project scope). Cancel with CancelRun. history works
// as in AskReport.
func (a *App) AskProject(projectID, question string, history []run.QATurn) (string, error) {
	return a.engine.AskProject(projectID, question, history)
}

func (a *App) CancelRun(runID string) { a.engine.Cancel(runID) }

// SaveQA / LoadQA persist a report's follow-up Q&A thread so it survives
// reopening the report and app restarts. The payload is the frontend's
// serialized turn list, stored verbatim beside the report.
func (a *App) SaveQA(projectID, reportID, data string) error {
	return a.store.SaveQA(projectID, reportID, data)
}

func (a *App) LoadQA(projectID, reportID string) (string, error) {
	return a.store.LoadQA(projectID, reportID)
}

// SetReview records a human's curation of a report: the "reviewed" mark and an
// optional note. ReviewedAt is stamped server-side — set fresh when a report is
// first marked reviewed, preserved across note edits, cleared when unmarked —
// so the timestamp reflects the actual review, not the client's clock. Returns
// the saved review (with the authoritative timestamp) for the UI to apply.
func (a *App) SetReview(projectID, reportID string, reviewed bool, note string) (report.Review, error) {
	if len(note) > maxReviewNoteBytes {
		return report.Review{}, fmt.Errorf("note is too long to save (%d bytes, limit %d)", len(note), maxReviewNoteBytes)
	}
	// Read-modify-write of the sidecar — serialized, see App.reviewMu.
	a.reviewMu.Lock()
	defer a.reviewMu.Unlock()
	prev, err := a.store.LoadReview(projectID, reportID)
	if err != nil {
		return report.Review{}, err
	}
	r := report.Review{Reviewed: reviewed, Note: note}
	if reviewed {
		if prev.Reviewed && !prev.ReviewedAt.IsZero() {
			r.ReviewedAt = prev.ReviewedAt // keep the original review time across note edits
		} else {
			r.ReviewedAt = time.Now()
		}
	}
	if err := a.store.SaveReview(projectID, reportID, r); err != nil {
		return report.Review{}, err
	}
	return r, nil
}

// ListReviews returns every saved review in a project keyed by report ID, so
// the UI can show reviewed/annotated marks without a call per report.
func (a *App) ListReviews(projectID string) (map[string]report.Review, error) {
	return a.store.ListReviews(projectID)
}

// SaveProjectQA / LoadProjectQA persist the project-wide "ask the codebase"
// thread, separate from any single report's Q&A.
func (a *App) SaveProjectQA(projectID, data string) error {
	return a.store.SaveProjectQA(projectID, data)
}

func (a *App) LoadProjectQA(projectID string) (string, error) {
	return a.store.LoadProjectQA(projectID)
}
