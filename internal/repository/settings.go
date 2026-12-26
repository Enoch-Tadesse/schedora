package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// SettingsCacheTTL is how long settings are served from memory.
const SettingsCacheTTL = 30 * time.Second

// PlatformSettings are the platform-wide limits of TSP §3.2.
type PlatformSettings struct {
	MaxCancellationCutoffHours int
	MaxDepositPercentBP        int
	MaxRescheduleLimit         int
	MaxPendingPerCustomer      int
	MaxFuturePerProvider       int
	MaxBookingsPerDay          int
	StrikeDepositThreshold     int
	StrikeBlockThreshold       int
	StrikeLifetimeDays         int
	QuietHoursStart            string // "HH:MM" provider local time
	QuietHoursEnd              string
	MaxIncidentHours           int
	MinSupportedAppVersion     string
	MaxServiceMinutes          int
}

// SettingsReader reads platform_settings with a short in-process cache.
type SettingsReader struct {
	db *DB

	mu       sync.Mutex
	cached   *PlatformSettings
	loadedAt time.Time
}

// NewSettingsReader returns a reader.
func NewSettingsReader(db *DB) *SettingsReader { return &SettingsReader{db: db} }

// Get returns the settings, reloading after SettingsCacheTTL.
func (r *SettingsReader) Get(ctx context.Context) (PlatformSettings, error) {
	now := r.db.clock.Now()
	r.mu.Lock()
	if r.cached != nil && now.Sub(r.loadedAt) < SettingsCacheTTL {
		s := *r.cached
		r.mu.Unlock()
		return s, nil
	}
	r.mu.Unlock()

	var rows []sqlcgen.ListPlatformSettingsRow
	err := r.db.InTx(ctx, Scope{Kind: ScopePublic}, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		rows, err = sqlcgen.New(tx).ListPlatformSettings(ctx)
		return err
	})
	if err != nil {
		return PlatformSettings{}, fmt.Errorf("load platform settings: %w", err)
	}
	s, err := parseSettings(rows)
	if err != nil {
		return PlatformSettings{}, err
	}

	r.mu.Lock()
	r.cached = &s
	r.loadedAt = now
	r.mu.Unlock()
	return s, nil
}

// LoadSettings reads the settings inside a caller's transaction, for jobs that
// already hold one and must not wait for a second connection.
func LoadSettings(ctx context.Context, tx pgx.Tx) (PlatformSettings, error) {
	rows, err := sqlcgen.New(tx).ListPlatformSettings(ctx)
	if err != nil {
		return PlatformSettings{}, fmt.Errorf("load platform settings: %w", err)
	}
	return parseSettings(rows)
}

func parseSettings(rows []sqlcgen.ListPlatformSettingsRow) (PlatformSettings, error) {
	values := make(map[string]json.RawMessage, len(rows))
	for _, row := range rows {
		values[row.Key] = row.Value
	}
	var s PlatformSettings
	fields := []struct {
		key string
		dst any
	}{
		{"max_cancellation_cutoff_hours", &s.MaxCancellationCutoffHours},
		{"max_deposit_percent_bp", &s.MaxDepositPercentBP},
		{"max_reschedule_limit", &s.MaxRescheduleLimit},
		{"max_pending_per_customer", &s.MaxPendingPerCustomer},
		{"max_future_per_provider", &s.MaxFuturePerProvider},
		{"max_bookings_per_day", &s.MaxBookingsPerDay},
		{"strike_deposit_threshold", &s.StrikeDepositThreshold},
		{"strike_block_threshold", &s.StrikeBlockThreshold},
		{"strike_lifetime_days", &s.StrikeLifetimeDays},
		{"quiet_hours_start", &s.QuietHoursStart},
		{"quiet_hours_end", &s.QuietHoursEnd},
		{"max_incident_hours", &s.MaxIncidentHours},
		{"min_supported_app_version", &s.MinSupportedAppVersion},
		{"max_service_minutes", &s.MaxServiceMinutes},
	}
	for _, f := range fields {
		raw, ok := values[f.key]
		if !ok {
			return PlatformSettings{}, fmt.Errorf("platform setting %s is missing", f.key)
		}
		if err := json.Unmarshal(raw, f.dst); err != nil {
			return PlatformSettings{}, fmt.Errorf("platform setting %s: %w", f.key, err)
		}
	}
	return s, nil
}
