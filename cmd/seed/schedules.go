package main

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/platform/id"
)

func addisAbaba() *time.Location {
	loc, err := time.LoadLocation("Africa/Addis_Ababa")
	if err != nil {
		// Addis Ababa has had no DST since 1937; a fixed zone is exact.
		return time.FixedZone("EAT", 3*60*60)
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
// for Dawit (S05-T11). Rules start on 2026-01-01 so they cover any run date.
func seedSchedules(ctx context.Context, tx pgx.Tx, ownerID string) error {
	var rules []seedRule
	for wd := range 6 { // Monday to Saturday
		rules = append(rules, seedRule{weekday: wd, start: "08:00", end: "20:00"})
	}
	for wd := range 5 { // Hana: Monday to Friday, lunch at 12:30
		rules = append(rules, seedRule{staffID: staffHanaID, weekday: wd, start: "09:00", end: "17:00",
			breaks: [][2]string{{"12:30", "13:30"}}})
	}
	rules = append(rules, seedRule{staffID: staffHanaID, weekday: 5, start: "09:00", end: "14:00"})
	for wd := 1; wd <= 5; wd++ { // Dawit: Tuesday to Saturday
		rules = append(rules, seedRule{staffID: staffDawitID, weekday: wd, start: "10:00", end: "19:00",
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

	// Dawit is off on the next Friday at least two days away.
	loc := addisAbaba()
	day := time.Now().In(loc).AddDate(0, 0, 2)
	for day.Weekday() != time.Friday {
		day = day.AddDate(0, 0, 1)
	}
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
	if _, err := tx.Exec(ctx, `INSERT INTO time_off (id, provider_id, staff_id, kind, during, reason, created_by_user_id, created_at)
		VALUES ($1, $2, $3, 'day_off', tstzrange($4, $5, '[)'), 'Family visit', $6, now())
		ON CONFLICT (id) DO NOTHING`,
		"tof_seed0000000000000001", providerID, staffDawitID, start, start.AddDate(0, 0, 1), ownerID); err != nil {
		return fmt.Errorf("seed time off: %w", err)
	}
	return nil
}

type seedHoliday struct {
	name      string
	date      time.Time
	tentative bool
}

// seedHolidays writes Ethiopia's public holidays for year. Fixed-date holidays
// are firm; Ethiopian Easter and Good Friday are computed but marked
// tentative as movable; the Islamic holidays are estimates, tentative until an
// admin confirms them after moon sighting (S19).
func seedHolidays(ctx context.Context, tx pgx.Tx, year int) error {
	d := func(m time.Month, day int) time.Time { return time.Date(year, m, day, 0, 0, 0, 0, time.UTC) }
	// The Ethiopian calendar adds a sixth Pagume day before a Gregorian leap
	// year, which moves September holidays one day later.
	sep := 0
	if isLeap(year + 1) {
		sep = 1
	}
	timket := 19
	if isLeap(year) {
		timket = 20
	}
	easter := orthodoxEaster(year)
	list := []seedHoliday{
		{"Ethiopian Christmas", d(time.January, 7), false},
		{"Epiphany", d(time.January, timket), false},
		{"Adwa Victory Day", d(time.March, 2), false},
		{"International Labour Day", d(time.May, 1), false},
		{"Patriots' Victory Day", d(time.May, 5), false},
		{"Downfall of the Derg", d(time.May, 28), false},
		{"Ethiopian New Year", d(time.September, 11+sep), false},
		{"Finding of the True Cross", d(time.September, 27+sep), false},
		{"Ethiopian Good Friday", easter.AddDate(0, 0, -2), true},
		{"Ethiopian Easter", easter, true},
	}
	if est, ok := islamicEstimates[year]; ok {
		list = append(list,
			seedHoliday{"Eid al-Fitr", est[0], true},
			seedHoliday{"Eid al-Adha", est[1], true},
			seedHoliday{"Mawlid", est[2], true},
		)
	} else {
		fmt.Printf("no Islamic holiday estimates for %d; add them in islamicEstimates\n", year)
	}
	for _, h := range list {
		if _, err := tx.Exec(ctx, `INSERT INTO public_holidays (id, name, local_date, tentative)
			VALUES ($1, $2, $3, $4) ON CONFLICT (name, local_date) DO NOTHING`,
			id.New(id.PublicHoliday), h.name, h.date, h.tentative); err != nil {
			return fmt.Errorf("seed holiday %s: %w", h.name, err)
		}
	}
	return nil
}

// islamicEstimates are expected dates of Eid al-Fitr, Eid al-Adha and Mawlid;
// the real dates depend on moon sighting.
var islamicEstimates = map[int][3]time.Time{
	2026: {date(2026, 3, 20), date(2026, 5, 27), date(2026, 8, 26)},
	2027: {date(2027, 3, 10), date(2027, 5, 17), date(2027, 8, 15)},
	2028: {date(2028, 2, 27), date(2028, 5, 5), date(2028, 8, 4)},
}

func date(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func isLeap(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

// orthodoxEaster returns Orthodox Easter as a Gregorian date (Meeus' Julian
// algorithm plus the 13-day offset valid from 1900 to 2099).
func orthodoxEaster(year int) time.Time {
	a, b, c := year%4, year%7, year%19
	dd := (19*c + 15) % 30
	e := (2*a + 4*b - dd + 34) % 7
	month := (dd + e + 114) / 31
	day := (dd+e+114)%31 + 1
	return time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC).AddDate(0, 0, 13)
}
