// Package availability computes bookable slots from schedule rules, breaks,
// time off and busy ranges (TSP §5.3). It is pure: callers load the rows and
// pass them in, together with the clock.
package availability

import (
	"fmt"
	"time"
)

// Date is a civil (wall-calendar) date in the provider's zone.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

// ParseDate reads YYYY-MM-DD.
func ParseDate(s string) (Date, error) {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return Date{}, fmt.Errorf("availability: invalid date %q: %w", s, err)
	}
	return DateOf(t), nil
}

// DateOf returns the calendar date of t in t's location.
func DateOf(t time.Time) Date {
	y, m, d := t.Date()
	return Date{Year: y, Month: m, Day: d}
}

// Today returns now's local date in loc.
func Today(now time.Time, loc *time.Location) Date { return DateOf(now.In(loc)) }

// String formats as YYYY-MM-DD.
func (d Date) String() string { return fmt.Sprintf("%04d-%02d-%02d", d.Year, d.Month, d.Day) }

// Time returns midnight UTC of the date, for storage as a SQL date.
func (d Date) Time() time.Time { return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC) }

// AddDays returns the date n days later (or earlier when n < 0).
func (d Date) AddDays(n int) Date { return DateOf(d.Time().AddDate(0, 0, n)) }

// Before reports whether d is earlier than o.
func (d Date) Before(o Date) bool { return d.day() < o.day() }

// After reports whether d is later than o.
func (d Date) After(o Date) bool { return d.day() > o.day() }

// DaysUntil returns o minus d in days.
func (d Date) DaysUntil(o Date) int { return int(o.day() - d.day()) }

// Weekday returns 0 for Monday through 6 for Sunday, as schedule_rules does.
func (d Date) Weekday() int { return (int(d.Time().Weekday()) + 6) % 7 }

// IsZero reports whether d is the zero date.
func (d Date) IsZero() bool { return d == Date{} }

// day counts days since 1970-01-01.
func (d Date) day() int64 { return d.Time().Unix() / 86400 }

func dateFromDay(n int64) Date { return DateOf(time.Unix(n*86400, 0).UTC()) }

// MinutesPerDay is the size of one local day on the wall-clock axis.
const MinutesPerDay = 24 * 60

// wall is a local wall-clock instant: days since 1970-01-01 times 1440 plus
// the minute of the day. It ignores DST, so rules and breaks combine on it
// before conversion to UTC.
type wall int64

func wallOf(d Date, minute int) wall { return wall(d.day()*MinutesPerDay + int64(minute)) }

func (w wall) date() Date { return dateFromDay(floorDiv(int64(w), MinutesPerDay)) }

func (w wall) minute() int { return int(int64(w) - floorDiv(int64(w), MinutesPerDay)*MinutesPerDay) }

func floorDiv(a, b int64) int64 {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

// naive is the wall time read as if it were UTC.
func (w wall) naive() time.Time {
	d := w.date()
	m := w.minute()
	return time.Date(d.Year, d.Month, d.Day, m/60, m%60, 0, 0, time.UTC)
}

// resolve converts a wall time in loc to an instant. An ambiguous time (DST
// overlap) resolves to its first occurrence. A time inside a DST gap returns
// exact = false and the first instant after the gap.
func (w wall) resolve(loc *time.Location) (t time.Time, exact bool) {
	naive := w.naive()
	offsets := make([]int, 0, 3)
	for _, probe := range []time.Duration{-24 * time.Hour, 0, 24 * time.Hour} {
		_, off := naive.Add(probe).In(loc).Zone()
		if !containsInt(offsets, off) {
			offsets = append(offsets, off)
		}
	}
	var first, gapEnd time.Time
	for _, off := range offsets {
		cand := naive.Add(-time.Duration(off) * time.Second)
		if sameWall(cand.In(loc), naive) {
			if first.IsZero() || cand.Before(first) {
				first = cand
			}
			continue
		}
		// Read with the offset before a forward jump, the wall time lands
		// after the jump; the zone it lands in starts at the gap's end.
		if wallAfter(cand.In(loc), naive) {
			start, _ := cand.In(loc).ZoneBounds()
			if !start.IsZero() && (gapEnd.IsZero() || start.Before(gapEnd)) {
				gapEnd = start
			}
		}
	}
	if !first.IsZero() {
		return first, true
	}
	if gapEnd.IsZero() {
		// Unreachable for real zones; fall back to Go's normalization.
		d := w.date()
		m := w.minute()
		return time.Date(d.Year, d.Month, d.Day, m/60, m%60, 0, 0, loc), false
	}
	return gapEnd, false
}

func sameWall(local, naive time.Time) bool {
	y1, m1, d1 := local.Date()
	y2, m2, d2 := naive.Date()
	return y1 == y2 && m1 == m2 && d1 == d2 && local.Hour() == naive.Hour() && local.Minute() == naive.Minute()
}

// wallAfter reports whether local's wall clock is later than naive's.
func wallAfter(local, naive time.Time) bool {
	l := time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), local.Minute(), 0, 0, time.UTC)
	return l.After(naive)
}

func containsInt(xs []int, v int) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}
