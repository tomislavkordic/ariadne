package main

import (
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Notify sends a system notification — the frontend calls it when a run
// finishes, fails or parks while the window is NOT focused (it owns that fact:
// document.hasFocus). Runs take minutes and a park waits for a click, so this
// is how the app says "I need you" without being watched.
//
// Three silences, none an error to the caller: the preference is off
// (config.json notify_in_background, read per call so a Settings save applies
// at once); there is no window context (unit tests, and any headless path);
// or the platform refused — macOS asks the user for authorization on the first
// notification, and a denial is logged once and then honoured quietly. A
// notification is a convenience, so nothing here may fail the run that earned it.
func (a *App) Notify(title, body string) error {
	a.cfgMu.Lock()
	enabled := a.cfg.NotifyInBackground
	a.cfgMu.Unlock()
	if !enabled || a.ctx == nil {
		return nil
	}
	if !a.notifyAuthorized() {
		return nil
	}
	// A fresh id per notification, or the platform coalesces them into one.
	id := fmt.Sprintf("clew-%d", time.Now().UnixNano())
	if err := runtime.SendNotification(a.ctx, runtime.NotificationOptions{
		ID: id, Title: title, Body: body,
	}); err != nil {
		log.Printf("clew: notification not sent: %v", err)
	}
	return nil
}

// notifyAuthorized asks the platform ONCE per process (macOS prompts the user;
// the others always allow) and remembers the answer.
func (a *App) notifyAuthorized() bool {
	a.notifyOnce.Do(func() {
		if !runtime.IsNotificationAvailable(a.ctx) {
			log.Printf("clew: system notifications are not available on this platform/build; background notifications are off")
			return
		}
		ok, err := runtime.RequestNotificationAuthorization(a.ctx)
		if err != nil {
			log.Printf("clew: notification authorization failed (%v); background notifications are off", err)
			return
		}
		if !ok {
			log.Printf("clew: notifications were not authorized; background notifications are off (allow Ariadne in System Settings → Notifications to turn them on)")
			return
		}
		a.notifyOK = true
	})
	return a.notifyOK
}

// initNotifications wires the platform side at startup: the delegate macOS
// needs before any notification can be delivered, and a click on a delivered
// notification bringing the window forward — the whole point of being told a
// run parked is to go and resume it.
func (a *App) initNotifications() {
	if err := runtime.InitializeNotifications(a.ctx); err != nil {
		log.Printf("clew: notifications unavailable: %v", err)
		return
	}
	runtime.OnNotificationResponse(a.ctx, func(runtime.NotificationResult) {
		runtime.WindowUnminimise(a.ctx)
		runtime.WindowShow(a.ctx)
	})
}

// notifyState is embedded in App: the once-per-process authorization answer.
type notifyState struct {
	notifyOnce sync.Once
	notifyOK   bool
}
