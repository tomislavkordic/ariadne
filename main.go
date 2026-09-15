package main

import (
	"embed"
	"encoding/json"
	"io"
	"log"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"

	"clew/internal/config"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed wails.json
var wailsConfig []byte

// appVersion returns the product version to display, read from wails.json's
// info.productVersion — the same field Wails stamps into the macOS app bundle,
// so the About dialog and the bundle stay in sync from one source. Edit the
// version there. Falls back to "dev" for an unversioned build.
func appVersion() string { return versionFrom(wailsConfig) }

// versionFrom is appVersion over an explicit wails.json body, so the fallback
// can be tested without swapping the embedded file.
func versionFrom(wailsJSON []byte) string {
	var c struct {
		Info struct {
			ProductVersion string `json:"productVersion"`
		} `json:"info"`
	}
	if err := json.Unmarshal(wailsJSON, &c); err == nil && c.Info.ProductVersion != "" {
		return c.Info.ProductVersion
	}
	return "dev"
}

func main() {
	// Tee the standard logger to ~/.clew/clew.log so the diagnostics the app
	// emits (skipped malformed modules, set-aside corrupt config, recovered run
	// panics, and startup failures — see App.startup) survive in a Finder
	// launch, where stderr goes nowhere. stderr is kept in the writer set so
	// `wails dev` still shows logs in the terminal.
	//
	// Note this redirects only the log package: the Go runtime writes an
	// unrecovered panic's trace directly to fd 2, so anything that panics
	// outside a recover() is still terminal-only. startup and the run engine
	// both log through this before panicking or degrading, which covers the
	// paths that actually kill or silently degrade the app.
	if logFile, err := config.OpenLog(); err == nil {
		log.SetOutput(io.MultiWriter(os.Stderr, logFile))
	} else {
		// stderr is the only place left to say so — enough for `wails dev` and a
		// terminal launch; a Finder launch runs without a log file and Settings →
		// Tools' "Open log" reports that there is none.
		log.Printf("clew: could not open ~/.clew/clew.log (%v); logging to stderr only", err)
	}

	app := NewApp()
	err := wails.Run(&options.App{
		Title:            "Ariadne",
		Width:            1200,
		Height:           800,
		MinWidth:         900,
		MinHeight:        600,
		BackgroundColour: &options.RGBA{R: 18, G: 22, B: 28, A: 255},
		AssetServer:      &assetserver.Options{Assets: assets},
		OnStartup:        app.startup,
		OnShutdown:       app.shutdown,
		Bind:             []interface{}{app},
		// A file or URL dropped onto the window is, by WebKit default, a
		// top-level navigation — one the click guard (linkPolicy) cannot see,
		// and the webview holds the Go bridge (docs/invariants/10). The
		// frontend also preventDefaults drop events; this is the host-side half.
		DragAndDrop: &options.DragAndDrop{DisableWebViewDrop: true},
		// EnableDefaultContextMenu stays UNSET on purpose: the webview's own
		// link context menu ("Open Link") navigates without a click event, so
		// the guard never sees it. Wails shows that menu only in dev/debug
		// builds unless this option is on (docs/invariants/10, "The context
		// menu"). Turning it on is a navigation-surface change, not a UI nicety.
		Mac: &mac.Options{
			TitleBar: mac.TitleBarHiddenInset(),
			About:    &mac.AboutInfo{Title: "Ariadne " + appVersion(), Message: "Find your way through an unfamiliar codebase — and stay current after."},
		},
	})
	if err != nil {
		// log, not println: println writes straight to fd 2 and bypasses the tee
		// set up above, so a Finder launch (no attached terminal) would lose the
		// reason the app failed to start — the one launch failure that returns
		// instead of panicking, and the one clew.log is documented to explain.
		log.Printf("clew: wails.Run failed: %v", err)
		// A failed launch must not report success to whoever started it (a
		// shell wrapper, `open -W`, a scripted launch): returning from main
		// here exited 0.
		os.Exit(1)
	}
}
