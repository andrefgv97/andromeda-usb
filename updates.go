package main

import (
	"andromeda.usb/internal/selfupdate"
	"context"
	"time"
)

// Check once per UI launch, never in a privileged worker. A failed update
// must not block ISO retrieval, device discovery, or verification.
func (a *app) checkUpdates() func() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	done := make(chan struct{})
	report := func(msg string) {
		a.mu.Lock()
		a.v.Updater = msg
		a.mu.Unlock()
	}
	go func() {
		defer close(done)
		if err := selfupdate.Run(ctx, appVersion, report); err != nil && ctx.Err() == nil {
			report("No se pudo actualizar la app. Se volverá a intentar al abrirla.")
		}
	}()
	// Wait for any in-progress atomic replacement before the process exits.
	return func() { cancel(); <-done }
}
