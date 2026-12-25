// Command api runs the Schedora HTTP API server.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	// Embedded zone database: provider zones must load in minimal images.
	_ "time/tzdata"

	"github.com/redis/go-redis/v9"

	deliveryhttp "github.com/schedora/schedora/internal/delivery/http"
	"github.com/schedora/schedora/internal/platform"
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/platform/availcache"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/cursor"
	"github.com/schedora/schedora/internal/platform/metrics"
	"github.com/schedora/schedora/internal/platform/oidc"
	"github.com/schedora/schedora/internal/platform/push"
	"github.com/schedora/schedora/internal/platform/ratelimit"
	"github.com/schedora/schedora/internal/platform/storage"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/usecase"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "api:", err)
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
	clk := clock.System{}

	pool, err := repository.NewPool(ctx, cfg.DatabaseURL, cfg.DBAppRole)
	if err != nil {
		return err
	}
	defer pool.Close()
	db := repository.NewDB(pool, clk, m)
	settings := repository.NewSettingsReader(db)

	jwtMgr, err := auth.NewJWTManager(cfg.JWTSigningKey, cfg.JWTPreviousPublicKey)
	if err != nil {
		return err
	}
	cursorSigner, err := cursor.NewSigner(cfg.CursorKey, clk)
	if err != nil {
		return err
	}
	oidcClient := oidc.NewClient(cfg.Telegram, cfg.Google)
	authSvc := usecase.NewAuthService(usecase.AuthDeps{
		DB:               db,
		Clock:            clk,
		Logger:           logger,
		OIDC:             oidcClient,
		JWT:              jwtMgr,
		Cursors:          cursorSigner,
		Outbox:           repository.NewOutboxWriter(clk),
		TOTPEncKey:       cfg.TOTPEncryptionKey,
		TombstoneHMACKey: cfg.TombstoneHMACKey,
		APIBaseURL:       cfg.APIBaseURL,
	})

	providerSvc := usecase.NewProviderService(usecase.ProviderDeps{
		DB:                     db,
		Clock:                  clk,
		Logger:                 logger,
		Settings:               settings,
		Cursors:                cursorSigner,
		Audit:                  repository.NewAuditWriter(clk),
		WebBaseURL:             cfg.WebBaseURL,
		VerifiedPhoneAvailable: cfg.Features.VerifiedPhoneRequirement,
	})

	// Short timeouts and a single dial attempt keep a Redis outage from adding
	// latency: the rate limiter falls back per OD-05 instead.
	rdb := redis.NewClient(&redis.Options{
		Addr: cfg.RedisAddr, Password: cfg.RedisPassword,
		DialTimeout: 500 * time.Millisecond, DialerRetries: 1,
		ReadTimeout: 500 * time.Millisecond, WriteTimeout: 500 * time.Millisecond,
	})
	defer func() { _ = rdb.Close() }()
	limiter := ratelimit.New(rdb, clk, logger, m, "rl:")
	availabilitySvc := usecase.NewAvailabilityService(usecase.AvailabilityDeps{
		DB:     db,
		Clock:  clk,
		Logger: logger,
		Cache:  availcache.New(rdb, ""),
	})

	bookingSvc := usecase.NewBookingService(usecase.BookingDeps{
		DB:                     db,
		Clock:                  clk,
		Logger:                 logger,
		Settings:               settings,
		Cursors:                cursorSigner,
		APIBaseURL:             cfg.APIBaseURL,
		WebBaseURL:             cfg.WebBaseURL,
		VerifiedPhoneAvailable: cfg.Features.VerifiedPhoneRequirement,
	})

	files, err := newStorage(ctx, cfg, clk, logger)
	if err != nil {
		return err
	}

	pushSigner, err := push.NewSigner(cfg.NotificationKey)
	if err != nil {
		return err
	}
	server := deliveryhttp.NewServer(deliveryhttp.ServerDeps{
		Notifications: usecase.NewNotificationService(usecase.NotificationDeps{
			DB: db, Clock: clk, Cursors: cursorSigner, Signer: pushSigner, PublicKey: cfg.Push.Keys.Public,
			Endpoints: push.Endpoints{AllowFake: cfg.Push.FakeURL != ""}, Bookings: bookingSvc,
		}),
		Attachments:  usecase.NewAttachmentService(db, clk, files),
		Search:       usecase.NewSearchService(db, clk, cursorSigner),
		Admin:        usecase.NewAdminService(usecase.AdminDeps{DB: db, Clock: clk, Cursors: cursorSigner}),
		Logger:       logger,
		Postgres:     deliveryhttp.PingFunc(pool.Ping),
		Redis:        deliveryhttp.PingFunc(func(ctx context.Context) error { return rdb.Ping(ctx).Err() }),
		Auth:         authSvc,
		Providers:    providerSvc,
		Availability: availabilitySvc,
		Bookings:     bookingSvc,
		Idempotency:  deliveryhttp.NewIdempotencyRunner(repository.NewIdempotencyStore(db), logger),
		Limiter:      limiter,
		CookieSecure: cfg.CookieSecure,
		WebBaseURL:   cfg.WebBaseURL,
	})
	router := deliveryhttp.NewRouter(server, deliveryhttp.RouterOptions{
		Logger:      logger,
		Metrics:     m,
		CORSOrigins: cfg.CORSOrigins,
		MinVersion: func(ctx context.Context) (string, error) {
			s, err := settings.Get(ctx)
			return s.MinSupportedAppVersion, err
		},
		Limiter: limiter,
		RouteLimits: deliveryhttp.AuthRateLimitsWithSignin(cfg.SigninRateLimitPerMinute).
			Merge(deliveryhttp.AvailabilityRateLimits()).
			Merge(deliveryhttp.BookingRateLimits()).
			Merge(deliveryhttp.CaseRateLimits()).
			Merge(deliveryhttp.SearchRateLimits()).
			Merge(deliveryhttp.NotificationRateLimits()).
			Merge(deliveryhttp.AdminRateLimits()),
		JWT:         jwtMgr,
		Clock:       clk,
		TouchActive: authSvc.TouchLastActive,
		Swagger:     true,
	})

	apiSrv := &http.Server{Addr: cfg.APIAddr, Handler: router, ReadHeaderTimeout: 5 * time.Second}
	metricsSrv := &http.Server{Addr: cfg.APIMetricsAddr, Handler: metricsMux(m), ReadHeaderTimeout: 5 * time.Second}

	errCh := make(chan error, 2)
	go serve(apiSrv, "api", logger, errCh)
	go serve(metricsSrv, "metrics", logger, errCh)
	logger.Info("api started", "addr", cfg.APIAddr, "metrics_addr", cfg.APIMetricsAddr, "env", cfg.AppEnv)

	select {
	case <-ctx.Done():
	case err := <-errCh:
		return err
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = errors.Join(apiSrv.Shutdown(shutdownCtx), metricsSrv.Shutdown(shutdownCtx))
	logger.Info("api stopped")
	return err
}

func metricsMux(m *metrics.App) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", m.Registry.Handler())
	return mux
}

func serve(srv *http.Server, name string, logger *slog.Logger, errCh chan<- error) {
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("server failed", "server", name, "error", err)
		errCh <- fmt.Errorf("%s server: %w", name, err)
	}
}

// newStorage connects uploads to the object store. The server writes to its
// internal address; links are signed for the one browsers use.
func newStorage(ctx context.Context, cfg platform.Config, clk clock.Clock, logger *slog.Logger) (*storage.Client, error) {
	o := storage.Options{
		PublicURL: cfg.Storage.Endpoint, Region: cfg.Storage.Region, Bucket: cfg.Storage.Bucket,
		AccessKey: cfg.Storage.AccessKey, SecretKey: cfg.Storage.SecretKey,
	}
	internal, err := storage.NewPresigner(o, clk)
	if err != nil {
		return nil, err
	}
	if cfg.Storage.PublicURL != "" {
		o.PublicURL = cfg.Storage.PublicURL
	}
	public, err := storage.NewPresigner(o, clk)
	if err != nil {
		return nil, err
	}
	files := storage.NewClient(internal, public)
	if cfg.AppEnv == platform.EnvDevelopment {
		if err := files.CreateBucket(ctx); err != nil {
			logger.Warn("uploads will fail until the bucket exists", "bucket", cfg.Storage.Bucket, "error", err)
		}
	}
	return files, nil
}
