package main

import (
	"testing"
	"time"
)

func TestOrthodoxEaster(t *testing.T) {
	for year, want := range map[int]string{
		2024: "2024-05-05",
		2025: "2025-04-20",
		2026: "2026-04-12",
		2027: "2027-05-02",
	} {
		if got := orthodoxEaster(year).Format(time.DateOnly); got != want {
			t.Errorf("orthodoxEaster(%d) = %s, want %s", year, got, want)
		}
	}
}
