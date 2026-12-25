package worker

import (
	"testing"
	"time"
)

func TestNextDaily(t *testing.T) {
	t.Parallel()
	const at = 2 * time.Hour
	due := time.Date(2026, 6, 2, 2, 0, 0, 0, time.UTC)
	for _, tt := range []struct{ now, want time.Time }{
		{due.Add(-time.Second), due},
		{due, due.AddDate(0, 0, 1)},
		{due.Add(20 * time.Hour), due.AddDate(0, 0, 1)},
		{time.Date(2026, 6, 2, 1, 0, 0, 0, time.FixedZone("EAT", 3*3600)), due.AddDate(0, 0, 0)},
	} {
		if got := nextDaily(tt.now, at); !got.Equal(tt.want) {
			t.Errorf("nextDaily(%s) = %s, want %s", tt.now, got, tt.want)
		}
	}
}
