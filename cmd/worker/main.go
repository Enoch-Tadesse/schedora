// Command worker runs the background outbox dispatcher and scheduled jobs.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/schedora/schedora/internal/platform"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/metrics"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/worker"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "worker:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := platform.LoadConfig()
	if err != nil {
		return err
	}
	logger := platform.NewLogger(cfg.LogLevel, os.Stdout)
	for _, w := range cfg.Warnings {
		logger.Warn("configuration fallback", "detail", w)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	m := metrics.NewApp()
	pool, err := repository.NewPool(ctx, cfg.DatabaseURL, cfg.DBWorkerRole)
	if err != nil {
		return err
	}
	defer pool.Close()
	db := repository.NewDB(pool, clock.System{}, m)

	dispatcher := worker.NewOutboxDispatcher(db, logger, m)
	// No handlers are registered yet; notification handlers arrive in later stages.

	mux := http.NewServeMux()
	mux.Handle("GET /metrics", m.Registry.Handler())
	metricsSrv := &http.Server{Addr: cfg.WorkerMetricsAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	errCh := make(chan error, 1)
	go func() {
		if err := metricsSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("metrics server: %w", err)
		}
	}()

	logger.Info("worker started", "env", cfg.AppEnv, "metrics_addr", cfg.WorkerMetricsAddr)
	done := make(chan error, 1)
	go func() { done <- dispatcher.Run(ctx) }()

	select {
	case err = <-errCh:
		stop()
		err = errors.Join(err, <-done)
	case err = <-done:
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = errors.Join(err, metricsSrv.Shutdown(shutdownCtx))
	logger.Info("worker stopped")
	return err
}
