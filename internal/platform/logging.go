package platform

import (
	"io"
	"log/slog"

	"github.com/schedora/schedora/internal/platform/redact"
)

// NewLogger returns a JSON logger that drops credential attributes and masks
// phone numbers in every string value (TSP §6.2).
func NewLogger(level slog.Level, w io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:       level,
		ReplaceAttr: redactAttr,
	}))
}

func redactAttr(_ []string, a slog.Attr) slog.Attr {
	if a.Key == slog.TimeKey && a.Value.Kind() == slog.KindTime {
		return slog.Time(a.Key, a.Value.Time().UTC())
	}
	if a.Key == slog.LevelKey {
		return a
	}
	if redact.IsSensitiveKey(a.Key) {
		return slog.Attr{}
	}
	v := a.Value.Resolve()
	switch v.Kind() {
	case slog.KindString:
		return slog.String(a.Key, redact.MaskPhones(v.String()))
	case slog.KindAny:
		switch t := v.Any().(type) {
		case error:
			return slog.String(a.Key, redact.MaskPhones(t.Error()))
		case []byte:
			return slog.String(a.Key, redact.MaskPhones(string(t)))
		}
	}
	return a
}
