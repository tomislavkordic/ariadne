package main

// The webview half of the engine's real-mermaid validation (run.MermaidCheck).
//
// Go-side module.Validate is deliberately prefix-only, so a diagram that goes
// syntactically wrong past its first token would be stored, billed, and meet
// the user as "Diagram failed to render" over a raw source dump. The parser that
// DEFINES that failure — the mermaid the frontend bundles and renders with —
// already ships in the webview, so the check round-trips there instead of
// adding a JS runtime or a headless-browser spawn per run: the engine emits
// `mermaid:check` {id, source}, the frontend (useEngineEvents.ts subscribes,
// mermaidCheck.ts runs mermaid.parse) answers with
// `mermaid:verdict` {id, ok, error}, and this file correlates the two.
//
// The contract with the engine (see run.MermaidCheck) keeps three outcomes
// distinct: a verdict (ok / parse error, the latter feeding the retry-once
// prompt), and CANNOT-CHECK — no webview yet, a reloading frontend, a verdict
// that never arrives — which returns err so the engine degrades to the prefix
// check and logs, never failing a paid run on checking infrastructure.

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// mermaidCheckTimeout bounds the wait for the webview's verdict. The parse
// itself is milliseconds; what this really bounds is a frontend that cannot
// answer (mid-reload under wails dev, torn down mid-quit). Generous enough to
// survive a busy render loop, small next to the multi-minute run it gates.
const mermaidCheckTimeout = 5 * time.Second

type mermaidVerdict struct {
	OK    bool
	Error string
}

// mermaidWaiter correlates in-flight checks with their verdicts. IDs are a
// plain process-local counter — nothing here is persisted, so unlike
// run.procNonce and qaThread's turn uids there is no cross-restart collision
// to defend against.
type mermaidWaiter struct {
	mu      sync.Mutex
	seq     int
	pending map[string]chan mermaidVerdict
}

func (w *mermaidWaiter) register() (string, chan mermaidVerdict) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.pending == nil {
		w.pending = map[string]chan mermaidVerdict{}
	}
	w.seq++
	id := fmt.Sprintf("mm-%d", w.seq)
	// Buffered so a verdict landing in the races-with-timeout window never
	// blocks the Wails event dispatcher.
	ch := make(chan mermaidVerdict, 1)
	w.pending[id] = ch
	return id, ch
}

func (w *mermaidWaiter) unregister(id string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.pending, id)
}

// deliver routes a verdict to its waiter. A verdict for an unknown id — one
// that already timed out and unregistered — is dropped silently; the check it
// answered has already been degraded and logged. Removing the id on FIRST
// delivery also absorbs duplicate responders: under `wails dev` every
// connected frontend (native window + external browser) runs the
// mermaid:check listener and each answers, verified live — first verdict
// wins, the identical rest fall into the unknown-id drop.
func (w *mermaidWaiter) deliver(id string, v mermaidVerdict) {
	w.mu.Lock()
	ch, ok := w.pending[id]
	if ok {
		delete(w.pending, id)
	}
	w.mu.Unlock()
	if ok {
		ch <- v
	}
}

// checkMermaid is the run.MermaidCheck implementation NewEngine receives —
// wired in startup, where the mermaid:verdict listener is also attached.
func (a *App) checkMermaid(ctx context.Context, source string) (bool, string, error) {
	id, ch := a.mermaidWaits.register()
	defer a.mermaidWaits.unregister(id)
	runtime.EventsEmit(a.appCtx(), "mermaid:check", map[string]any{"id": id, "source": source})
	timer := time.NewTimer(mermaidCheckTimeout)
	defer timer.Stop() // an early verdict must not leave a timer live for 5s
	select {
	case v := <-ch:
		return v.OK, v.Error, nil
	case <-ctx.Done():
		return false, "", ctx.Err()
	case <-timer.C:
		return false, "", fmt.Errorf("no verdict from the webview within %s", mermaidCheckTimeout)
	}
}

// onMermaidVerdict handles mermaid:verdict events from the frontend. Wails
// delivers event payloads as decoded JSON (any), so the shape is read
// defensively: a payload with no usable id is a verdict nobody was waiting
// for, and a payload with a known id but NO boolean `ok` is dropped too —
// reading a missing field as false would deliver a REJECTION with an empty
// reason, and the engine would spend the paid retry on it. Dropped, the check
// times out into the cannot-check path, which degrades and logs.
func (a *App) onMermaidVerdict(data ...interface{}) {
	if len(data) == 0 {
		return
	}
	m, ok := data[0].(map[string]interface{})
	if !ok {
		return
	}
	id, _ := m["id"].(string)
	if id == "" {
		return
	}
	okv, has := m["ok"].(bool)
	if !has {
		return
	}
	errText, _ := m["error"].(string)
	a.mermaidWaits.deliver(id, mermaidVerdict{OK: okv, Error: errText})
}
