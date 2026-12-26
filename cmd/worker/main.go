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

	// Embedded zone database: provider zones must load in minimal images.
	_ "time/tzdata"

	"github.com/redis/go-redis/v9"

	"github.com/schedora/schedora/internal/platform"
	"github.com/schedora/schedora/internal/platform/availcache"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/metrics"
	"github.com/schedora/schedora/internal/platform/push"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/usecase"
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
	pool, err := repository.NewPool(ctx, cfg.DatabaseURL, cfg.DBWorkerRole, repository.JobTimeout)
	if err != nil {
		return err
	}
	defer pool.Close()
	db := repository.NewDB(pool, clock.System{}, m)

	// Short timeouts keep a Redis outage from stalling the dispatcher; a failed
	// cache.bump is retried with backoff.
	rdb := redis.NewClient(&redis.Options{
		Addr: cfg.RedisAddr, Password: cfg.RedisPassword,
		DialTimeout: 500 * time.Millisecond, DialerRetries: 1,
		ReadTimeout: 500 * time.Millisecond, WriteTimeout: 500 * time.Millisecond,
	})
	defer func() { _ = rdb.Close() }()

	dispatcher := worker.NewOutboxDispatcher(db, logger, m)
	worker.RegisterAvailabilityHandlers(dispatcher, availcache.New(rdb, ""), clock.System{})
	worker.RegisterReliabilityHandler(dispatcher, clock.System{})
	worker.RegisterNotificationHandlers(dispatcher, usecase.NewNotifier(clock.System{}))
	pushClient, err := push.NewClient(cfg.Push)
	if err != nil {
		return err
	}
	signer, err := push.NewSigner(cfg.NotificationKey)
	if err != nil {
		return err
	}
	go worker.NewPushSender(usecase.NewPusher(usecase.PusherDeps{
		DB: db, Client: pushClient, Signer: signer, Logger: logger, APIBaseURL: cfg.APIBaseURL,
	}), logger).Run(ctx)
	go worker.Every(ctx, time.Minute, "reminder_sender", logger, func(ctx context.Context) error {
		_, err := worker.SendReminders(ctx, db)
		return err
	})
	go worker.Every(ctx, 5*time.Minute, "receipt_checker", logger, func(ctx context.Context) error {
		_, err := worker.CheckReceipts(ctx, db)
		return err
	})
	sweep := worker.NewNextOpenSlotSweep(db, logger)
	go worker.Every(ctx, time.Hour, "next_open_slot_sweep", logger, func(ctx context.Context) error {
		_, err := sweep.RunOnce(ctx)
		return err
	})

	expiry := worker.NewPendingExpiry(db)
	go worker.Every(ctx, time.Minute, "pending_expiry", logger, func(ctx context.Context) error {
		_, err := expiry.RunOnce(ctx)
		return err
	})

	finished := worker.NewAutoCompletion(db)
	go worker.Every(ctx, 15*time.Minute, "auto_completion", logger, func(ctx context.Context) error {
		_, err := finished.RunOnce(ctx)
		return err
	})
	penalties := worker.NewPenaltySettlement(db, repository.NewSettingsReader(db), logger)
	go worker.Every(ctx, 15*time.Minute, "penalty_settlement", logger, func(ctx context.Context) error {
		_, err := penalties.RunOnce(ctx)
		return err
	})
	go worker.Daily(ctx, clock.System{}, 2*time.Hour, "strike_expiry", logger, func(ctx context.Context) error {
		_, err := worker.ExpireStrikes(ctx, db)
		return err
	})

	go worker.Daily(ctx, clock.System{}, time.Hour, "reliability_scores", logger, func(ctx context.Context) error {
		_, err := worker.RecomputeReliability(ctx, db)
		return err
	})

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
