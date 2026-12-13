// Command fakeoidc runs a local fake OIDC provider for development and tests.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	oidcserver "github.com/schedora/schedora/internal/testutil/fakeoidc/server"
)

const defaultHealthURL = "http://127.0.0.1:8090/healthz"

func main() {
	healthcheck := flag.Bool("healthcheck", false, "probe /healthz and exit")
	flag.Parse()

	if *healthcheck {
		os.Exit(runHealthcheck())
	}

	addr := os.Getenv("FAKEOIDC_ADDR")
	if addr == "" {
		addr = ":8090"
	}
	issuer := os.Getenv("FAKEOIDC_ISSUER")
	if issuer == "" {
		issuer = "http://localhost:8090"
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	prov, err := oidcserver.New(oidcserver.Config{Issuer: issuer})
	if err != nil {
		logger.Error("fakeoidc init failed", "error", err)
		os.Exit(1)
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           prov.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("fakeoidc started", "addr", addr, "issuer", issuer)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("fakeoidc server failed", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("fakeoidc shutdown failed", "error", err)
		os.Exit(1)
	}
	logger.Info("fakeoidc stopped")
}

func runHealthcheck() int {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, defaultHealthURL, nil)
	if err != nil {
		return 1
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 1
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
