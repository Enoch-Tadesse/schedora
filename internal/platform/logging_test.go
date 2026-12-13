package platform_test

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/schedora/schedora/internal/platform"
)

func TestNewLogger_RedactsAndWritesUTC(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger := platform.NewLogger(slog.LevelInfo, &buf)
	logger.Info("event",
		"phone", "+251911234567",
		"refresh_token", "rt-secret",
		"cookie", "sch_at=at-secret",
		"error", errors.New("lookup failed for 0911234567"),
		slog.Group("req", "authorization", "Bearer x-secret", "note", "call 0711234567"),
	)
	out := buf.String()
	for _, secret := range []string{"911234567", "711234567", "rt-secret", "at-secret", "x-secret"} {
		if strings.Contains(out, secret) {
			t.Errorf("log contains %q: %s", secret, out)
		}
	}
	if strings.Count(out, "***567") != 3 {
		t.Errorf("expected three masked phones: %s", out)
	}
	if !strings.Contains(out, `Z","level"`) {
		t.Errorf("time is not UTC: %s", out)
	}
}
