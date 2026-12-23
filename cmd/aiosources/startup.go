package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/theo-bnts/aiosources/internal/store"
)

// serverExit runs after all services and pools have closed. Exiting after a
// corruption report would make Docker repeat the same work against a database
// that needs intervention.
func serverExit(ctx, service context.Context, err error) error {
	cause := context.Cause(service)
	if !store.IsCorruptionError(cause) {
		return err
	}
	slog.Error("PostgreSQL reported corruption. AIOSources is offline. Stop the stack, preserve the volumes and check storage before restoring a verified backup.",
		"error", store.ErrorDetail(cause), "guide", "docs/DEPLOYMENT.md")
	<-ctx.Done()
	return nil
}

// Container logs identify a slow startup even before HTTP and activity logs
// are available. Stage names are fixed; configuration and secrets stay private.
func startupStage(enabled bool, stage string) func() {
	if !enabled {
		return func() {}
	}
	started := time.Now()
	slog.Info("Startup stage started", "stage", stage)
	return func() {
		slog.Info("Startup stage completed", "stage", stage, "duration_ms", time.Since(started).Milliseconds())
	}
}
