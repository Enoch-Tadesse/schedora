// Command worker runs the background outbox dispatcher and scheduled jobs.
package main

import (
	"context"
	"os/signal"
	"syscall"

	"github.com/schedora/schedora/internal/platform"
)

func main() {
	cfg := platform.LoadConfig()
	logger := platform.NewLogger(cfg.LogLevel)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	logger.Info("worker started", "env", cfg.AppEnv)
	<-ctx.Done()
	logger.Info("worker stopped")
}
