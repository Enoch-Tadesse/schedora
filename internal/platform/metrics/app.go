package metrics

// App holds the application metrics named in TSP §8 and PRD FR-084 that
// exist so far. Fields are nil-safe, so code may run with a nil *App.
type App struct {
	Registry *Registry

	HTTPRequestDuration *HistogramVec // method, route, status
	DBConflicts         *CounterVec   // sqlstate (23P01 exclusion, 23505 unique)
	DBRetries           *CounterVec   // sqlstate (40P01 deadlock, 40001 serialization)
	OutboxEvents        *CounterVec   // result (processed, retry, failed)
	OutboxLagSeconds    *Gauge
	RedisFallback       *CounterVec // limiter, mode (local, fail_open)
}

// NewApp registers the application metrics on a new registry.
func NewApp() *App {
	r := NewRegistry()
	return &App{
		Registry: r,
		HTTPRequestDuration: r.NewHistogramVec("schedora_http_request_duration_seconds",
			"HTTP request duration in seconds.", DefaultBuckets, "method", "route", "status"),
		DBConflicts: r.NewCounterVec("schedora_db_conflicts_total",
			"Constraint conflicts raised by PostgreSQL.", "sqlstate"),
		DBRetries: r.NewCounterVec("schedora_db_retries_total",
			"Transactions retried after a deadlock or serialization failure.", "sqlstate"),
		OutboxEvents: r.NewCounterVec("schedora_outbox_events_total",
			"Outbox events handled by the dispatcher.", "result"),
		OutboxLagSeconds: r.NewGauge("schedora_outbox_lag_seconds",
			"Age in seconds of the oldest due pending outbox event."),
		RedisFallback: r.NewCounterVec("schedora_redis_fallback_total",
			"Rate-limit decisions taken without Redis.", "limiter", "mode"),
	}
}

// OrNoop returns m, or an App whose metrics all do nothing when m is nil.
func OrNoop(m *App) *App {
	if m == nil {
		return &App{}
	}
	return m
}
