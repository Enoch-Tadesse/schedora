// Command fakepush runs a local fake Web Push service for development and
// tests. A push to /send/{device} is kept in memory and read back, still
// encrypted, from GET /messages/{device}. A push to /status/{code}/{device} is
// answered with that code.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"
)

const defaultHealthURL = "http://127.0.0.1:8091/healthz"

func main() {
	healthcheck := flag.Bool("healthcheck", false, "probe /healthz and exit")
	flag.Parse()

	if *healthcheck {
		os.Exit(runHealthcheck())
	}

	addr := os.Getenv("FAKEPUSH_ADDR")
	if addr == "" {
		addr = ":8091"
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	in := &inbox{messages: map[string][]message{}}
	mux.HandleFunc("POST /send/{device}", in.receive)
	mux.HandleFunc("GET /messages/{device}", in.list)
	mux.HandleFunc("POST /status/{code}/{device}", func(w http.ResponseWriter, r *http.Request) {
		code, err := strconv.Atoi(r.PathValue("code"))
		if err != nil || code < 200 || code > 599 {
			code = http.StatusBadRequest
		}
		w.WriteHeader(code)
	})

	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("fakepush started", "addr", addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("fakepush server failed", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("fakepush shutdown failed", "error", err)
		os.Exit(1)
	}
	logger.Info("fakepush stopped")
}

// keep is how many messages are remembered per device.
const keep = 50

type message struct {
	Topic   string `json:"topic"`
	Urgency string `json:"urgency"`
	TTL     string `json:"ttl"`
	Body    []byte `json:"body"` // base64 in JSON
}

type inbox struct {
	mu       sync.Mutex
	messages map[string][]message
}

func (in *inbox) receive(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8*1024))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	device := r.PathValue("device")
	in.mu.Lock()
	defer in.mu.Unlock()
	list := append(in.messages[device], message{
		Topic: r.Header.Get("Topic"), Urgency: r.Header.Get("Urgency"), TTL: r.Header.Get("TTL"), Body: body,
	})
	in.messages[device] = list[max(0, len(list)-keep):]
	w.WriteHeader(http.StatusCreated)
}

func (in *inbox) list(w http.ResponseWriter, r *http.Request) {
	in.mu.Lock()
	defer in.mu.Unlock()
	list := in.messages[r.PathValue("device")]
	if list == nil {
		list = []message{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(list)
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
