package repository_test

import (
	"context"
	"testing"
	"time"

	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/testutil"
)

func TestSettingsReader_ReturnsSeededDefaults(t *testing.T) {
	t.Parallel()
	tdb := testutil.NewTestDB(t)
	r := repository.NewSettingsReader(repository.NewDB(tdb.PoolAs(t, "schedora_app"), clock.System{}, nil))
	got, err := r.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := repository.PlatformSettings{
		MaxCancellationCutoffHours: 72, MaxDepositPercentBP: 5000, MaxRescheduleLimit: 5,
		MaxPendingPerCustomer: 3, MaxFuturePerProvider: 2, MaxBookingsPerDay: 4,
		StrikeDepositThreshold: 3, StrikeBlockThreshold: 5, StrikeLifetimeDays: 365,
		QuietHoursStart: "21:00", QuietHoursEnd: "07:00", MaxIncidentHours: 72,
		MinSupportedAppVersion: "1.0.0", MaxServiceMinutes: 480,
	}
	if got != want {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestSettingsReader_CachesForTTL(t *testing.T) {
	t.Parallel()
	tdb := testutil.NewTestDB(t)
	c := clock.NewFixed(time.Date(2027, 1, 15, 6, 0, 0, 0, time.UTC))
	r := repository.NewSettingsReader(repository.NewDB(tdb.PoolAs(t, "schedora_app"), c, nil))
	ctx := context.Background()
	if _, err := r.Get(ctx); err != nil {
		t.Fatal(err)
	}
	adminExec(t, tdb, `UPDATE platform_settings SET value = '"2.0.0"' WHERE key = 'min_supported_app_version'`)

	c.Advance(repository.SettingsCacheTTL - time.Second)
	if s, _ := r.Get(ctx); s.MinSupportedAppVersion != "1.0.0" {
		t.Errorf("inside TTL got %s, want cached 1.0.0", s.MinSupportedAppVersion)
	}
	c.Advance(time.Second)
	if s, _ := r.Get(ctx); s.MinSupportedAppVersion != "2.0.0" {
		t.Errorf("after TTL got %s, want 2.0.0", s.MinSupportedAppVersion)
	}
}
