package main

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/platform/id"
)

func newYork() *time.Location {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		panic(err) // the zone database is built in
	}
	return loc
}

// seedRule is one weekly interval; weekday 0 is Monday.
type seedRule struct {
	staffID    string // empty: opening hours
	weekday    int
	start, end string
	breaks     [][2]string
}

// seedSchedules writes opening hours, staff rules with breaks and one day off
// for David (S05-T11). Rules start on 2026-01-01 so they cover any run date.
func seedSchedules(ctx context.Context, tx pgx.Tx, ownerID string) error {
	var rules []seedRule
	for wd := range 6 { // Monday to Saturday
		rules = append(rules, seedRule{weekday: wd, start: "08:00", end: "20:00"})
	}
	for wd := range 5 { // Hannah: Monday to Friday, lunch at 12:30
		rules = append(rules, seedRule{staffID: staffHannahID, weekday: wd, start: "09:00", end: "17:00",
			breaks: [][2]string{{"12:30", "13:30"}}})
	}
	rules = append(rules, seedRule{staffID: staffHannahID, weekday: 5, start: "09:00", end: "14:00"})
	for wd := 1; wd <= 5; wd++ { // David: Tuesday to Saturday
		rules = append(rules, seedRule{staffID: staffDavidID, weekday: wd, start: "10:00", end: "19:00",
			breaks: [][2]string{{"14:00", "14:30"}}})
	}

	nBreak := 0
	for i, r := range rules {
		ruleID := fmt.Sprintf("srl_seed%016d", i+1)
		var staff any
		if r.staffID != "" {
			staff = r.staffID
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schedule_rules (id, provider_id, staff_id, weekday, start_local, end_local, effective_from)
			VALUES ($1, $2, $3, $4, $5, $6, '2026-01-01') ON CONFLICT (id) DO NOTHING`,
			ruleID, providerID, staff, r.weekday, r.start, r.end); err != nil {
			return fmt.Errorf("seed schedule rule: %w", err)
		}
		for _, b := range r.breaks {
			nBreak++
			if _, err := tx.Exec(ctx, `INSERT INTO schedule_breaks (id, provider_id, staff_id, rule_id, start_local, end_local)
				VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (id) DO NOTHING`,
				fmt.Sprintf("brk_seed%016d", nBreak), providerID, r.staffID, ruleID, b[0], b[1]); err != nil {
				return fmt.Errorf("seed schedule break: %w", err)
			}
		}
	}

	// David is off on the next Friday at least two days away.
	loc := newYork()
	day := time.Now().In(loc).AddDate(0, 0, 2)
	for day.Weekday() != time.Friday {
		day = day.AddDate(0, 0, 1)
	}
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
	if _, err := tx.Exec(ctx, `INSERT INTO time_off (id, provider_id, staff_id, kind, during, reason, created_by_user_id, created_at)
		VALUES ($1, $2, $3, 'day_off', tstzrange($4, $5, '[)'), 'Family visit', $6, now())
		ON CONFLICT (id) DO NOTHING`,
		"tof_seed0000000000000001", providerID, staffDavidID, start, start.AddDate(0, 0, 1), ownerID); err != nil {
		return fmt.Errorf("seed time off: %w", err)
	}
	return nil
}

type seedHoliday struct {
	name string
	date time.Time
}

// seedHolidays writes the federal holidays of a year.
func seedHolidays(ctx context.Context, tx pgx.Tx, year int) error {
	for _, h := range federalHolidays(year) {
		if _, err := tx.Exec(ctx, `INSERT INTO public_holidays (id, name, local_date, tentative)
			VALUES ($1, $2, $3, false) ON CONFLICT (name, local_date) DO NOTHING`,
			id.New(id.PublicHoliday), h.name, h.date); err != nil {
			return fmt.Errorf("seed holiday %s: %w", h.name, err)
		}
	}
	return nil
}

func federalHolidays(year int) []seedHoliday {
	d := func(m time.Month, day int) time.Time { return time.Date(year, m, day, 0, 0, 0, 0, time.UTC) }
	// nth is the nth such weekday of a month.
	nth := func(n int, w time.Weekday, m time.Month) time.Time {
		first := d(m, 1)
		return first.AddDate(0, 0, (int(w-first.Weekday())+7)%7+7*(n-1))
	}
	memorial := d(time.May, 31)
	for memorial.Weekday() != time.Monday {
		memorial = memorial.AddDate(0, 0, -1)
	}
	return []seedHoliday{
		{"New Year's Day", d(time.January, 1)},
		{"Martin Luther King Jr. Day", nth(3, time.Monday, time.January)},
		{"Presidents' Day", nth(3, time.Monday, time.February)},
		{"Memorial Day", memorial},
		{"Juneteenth", d(time.June, 19)},
		{"Independence Day", d(time.July, 4)},
		{"Labor Day", nth(1, time.Monday, time.September)},
		{"Columbus Day", nth(2, time.Monday, time.October)},
		{"Veterans Day", d(time.November, 11)},
		{"Thanksgiving", nth(4, time.Thursday, time.November)},
		{"Christmas Day", d(time.December, 25)},
	}
}
