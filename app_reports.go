package main

import (
	"clew/internal/report"
)

// --- reports (list / read / delete / reveal) ---

// ListReports returns every stored report of a project, newest-first (every
// run, not only the newest per identity — the sidebar groups them). Headers
// only; ReadReport is the body path.
func (a *App) ListReports(projectID string) ([]report.Meta, error) {
	return a.store.List(projectID)
}

// ReportBody is one stored report with its body, as ReadReport returns it.
type ReportBody struct {
	Meta report.Meta `json:"meta"`
	Body string      `json:"body"`
}

// ReadReport returns one stored report's metadata and body. The body was
// bounded when it was written (the adapter's stdout cap), so it is read whole.
func (a *App) ReadReport(projectID, id string) (*ReportBody, error) {
	m, body, err := a.store.Get(projectID, id)
	if err != nil {
		return nil, err
	}
	return &ReportBody{Meta: m, Body: body}, nil
}

// DeleteReport permanently removes a stored report (body + metadata + the Q&A
// and review sidecars, if any). Irreversible; the frontend confirms before
// calling.
func (a *App) DeleteReport(projectID, id string) error {
	return a.store.Delete(projectID, id)
}

// RevealReport selects the stored report file in the OS file manager — reports are
// plain files on purpose, so "reveal" makes the storage tangible. The
// path comes from the store's own metadata, never from the caller.
func (a *App) RevealReport(projectID, id string) error {
	m, _, err := a.store.Get(projectID, id)
	if err != nil {
		return err
	}
	return revealFile(m.File)
}
