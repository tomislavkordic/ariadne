package main

import "testing"

// The waiter is the piece of app_mermaid.go testable without a webview: the
// correlation between in-flight checks and verdicts. checkMermaid itself
// needs a live Wails ctx (runtime.EventsEmit), and its failure mode there is
// exactly what the engine's degrade path + NewEngine's panic wrap absorb —
// covered from the engine side by TestEngineMermaidCheckUnavailableDegrades.
func TestMermaidWaiterCorrelatesVerdicts(t *testing.T) {
	var w mermaidWaiter

	id1, ch1 := w.register()
	id2, ch2 := w.register()
	if id1 == id2 {
		t.Fatalf("two registrations share an id: %s", id1)
	}

	// Verdicts land on THEIR waiter, whatever the delivery order.
	w.deliver(id2, mermaidVerdict{OK: false, Error: "Parse error on line 2"})
	w.deliver(id1, mermaidVerdict{OK: true})
	if v := <-ch1; !v.OK || v.Error != "" {
		t.Errorf("id1 verdict = %+v, want ok", v)
	}
	if v := <-ch2; v.OK || v.Error != "Parse error on line 2" {
		t.Errorf("id2 verdict = %+v, want the rejection", v)
	}

	// A verdict for an id that timed out and unregistered — or that never
	// existed — is dropped, not delivered to someone else's channel and not a
	// panic. Buffered channels make the non-delivery observable.
	id3, ch3 := w.register()
	w.unregister(id3)
	w.deliver(id3, mermaidVerdict{OK: true})
	w.deliver("mm-never-issued", mermaidVerdict{OK: true})
	select {
	case v := <-ch3:
		t.Errorf("verdict delivered to an unregistered waiter: %+v", v)
	default:
	}
}

// onMermaidVerdict reads a Wails event payload (decoded JSON, so
// map[string]interface{}) defensively — a malformed shape is a verdict nobody
// was waiting for, never a panic.
func TestOnMermaidVerdictDefensiveParsing(t *testing.T) {
	a := &App{}
	// None of these may panic or deliver anywhere.
	a.onMermaidVerdict()
	a.onMermaidVerdict("not a map")
	a.onMermaidVerdict(map[string]interface{}{"ok": true}) // no id
	a.onMermaidVerdict(map[string]interface{}{"id": 42, "ok": true})

	// A KNOWN id with no boolean `ok` must not be read as a rejection (an empty
	// "parser rejected" reason would spend the paid retry): dropped, so the
	// check times out into the cannot-check path instead.
	noOK, noOKCh := a.mermaidWaits.register()
	a.onMermaidVerdict(map[string]interface{}{"id": noOK, "error": "x"})
	a.onMermaidVerdict(map[string]interface{}{"id": noOK, "ok": "false"})
	select {
	case v := <-noOKCh:
		t.Fatalf("a verdict without a boolean ok was delivered as %+v", v)
	default:
	}
	a.mermaidWaits.unregister(noOK)

	id, ch := a.mermaidWaits.register()
	a.onMermaidVerdict(map[string]interface{}{"id": id, "ok": false, "error": "Expecting 'EOF'"})
	select {
	case v := <-ch:
		if v.OK || v.Error != "Expecting 'EOF'" {
			t.Errorf("verdict = %+v, want the parsed rejection", v)
		}
	default:
		t.Fatal("a well-formed verdict was not delivered")
	}
}
