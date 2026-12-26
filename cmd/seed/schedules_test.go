package main

import (
	"testing"
	"time"
)

func TestFederalHolidays(t *testing.T) {
	want := map[int]map[string]string{
		2026: {"Martin Luther King Jr. Day": "2026-01-19", "Memorial Day": "2026-05-25", "Labor Day": "2026-09-07", "Thanksgiving": "2026-11-26"},
		2027: {"Presidents' Day": "2027-02-15", "Memorial Day": "2027-05-31", "Columbus Day": "2027-10-11", "Thanksgiving": "2027-11-25"},
	}
	for year, days := range want {
		got := map[string]string{}
		for _, h := range federalHolidays(year) {
			got[h.name] = h.date.Format(time.DateOnly)
		}
		if len(got) != 11 {
			t.Errorf("%d has %d holidays, want 11", year, len(got))
		}
		for name, day := range days {
			if got[name] != day {
				t.Errorf("%s = %s, want %s", name, got[name], day)
			}
		}
	}
}
