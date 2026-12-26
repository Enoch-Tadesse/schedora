package availability

import "time"

// Rules for editing working time (TSP §3.2, §5.10, S13).

const minutesPerWeek = 7 * MinutesPerDay

// WeeklyInterval is one interval of a new weekly pattern. An end at or before
// the start means the interval ends on the next local date.
type WeeklyInterval struct {
	Weekday     int // 0 Monday to 6 Sunday
	StartMinute int
	EndMinute   int
}

// CheckWeek finds the first interval that cannot stand, and says why. It
// returns -1 when the pattern is sound.
func CheckWeek(week []WeeklyInterval) (int, string) {
	starts, ends := make([]int, len(week)), make([]int, len(week))
	for i, w := range week {
		switch {
		case w.Weekday < 0 || w.Weekday > 6:
			return i, "must have a weekday from 0 to 6"
		case w.StartMinute == w.EndMinute:
			return i, "must not start and end at the same time"
		}
		starts[i] = w.Weekday*MinutesPerDay + w.StartMinute
		ends[i] = w.Weekday*MinutesPerDay + w.EndMinute
		if w.EndMinute < w.StartMinute {
			ends[i] += MinutesPerDay
		}
		for j := range i {
			// Sunday night runs into Monday morning.
			for _, shift := range []int{-minutesPerWeek, 0, minutesPerWeek} {
				if starts[i]+shift < ends[j] && starts[j] < ends[i]+shift {
					return i, "must not overlap another interval"
				}
			}
		}
	}
	return -1, ""
}

// CheckBreaks finds the first break that lies outside the rule's interval or
// overlaps another one, or returns -1.
func CheckBreaks(r Rule, breaks []Break) (int, string) {
	day := Date{Year: 2000, Month: time.January, Day: 3}
	sp := span{start: wallOf(day, r.StartMinute), end: wallOf(day, r.EndMinute)}
	if sp.end <= sp.start {
		sp.end += MinutesPerDay
	}
	placed := make([]span, len(breaks))
	for i, b := range breaks {
		if b.StartMinute == b.EndMinute {
			return i, "must not start and end at the same time"
		}
		placed[i] = r.breakOn(day, b)
		if placed[i].start < sp.start || placed[i].end > sp.end {
			return i, "must be inside the working interval"
		}
		for _, o := range placed[:i] {
			if placed[i].start < o.end && o.start < placed[i].end {
				return i, "must not overlap another break"
			}
		}
	}
	return -1, ""
}

// CarryBreaks returns the breaks of the old rules of the same weekday that
// still fit inside r, so that new hours do not silently lose the lunch break.
func CarryBreaks(r Rule, old []Rule, breaks []Break) []Break {
	var out []Break
	for _, o := range old {
		if o.Weekday != r.Weekday {
			continue
		}
		for _, b := range breaks {
			if b.RuleID != o.ID {
				continue
			}
			b.RuleID = r.ID
			if i, _ := CheckBreaks(r, append(out[:len(out):len(out)], b)); i < 0 {
				out = append(out, b)
			}
		}
	}
	return out
}

// LocalTime resolves a local date and minute in loc. ok is false when the
// clock skips that time.
func LocalTime(d Date, minute int, loc *time.Location) (t time.Time, ok bool) {
	return wallOf(d, minute).resolve(loc)
}

// Loses reports whether a change of a calendar takes working time from a
// range that is already booked. A booking made after hours is not touched by
// hours it was outside of anyway, but time off laid over it counts.
func Loses(before, after Calendar, blocked Range) bool {
	return len(subtract(before.openIn(blocked), after.openIn(blocked))) > 0 ||
		len(subtract(clip(after.TimeOff, blocked), before.TimeOff)) > 0
}

// openIn returns the working time of cal inside r.
func (cal Calendar) openIn(r Range) []Range {
	from := DateOf(r.Start.In(cal.Location)).AddDays(-1)
	days := from.DaysUntil(DateOf(r.End.In(cal.Location))) + 2
	var open []Range
	for _, iv := range WorkingIntervals(cal, from, days) {
		open = append(open, subtract([]Range{iv.UTC}, cal.TimeOff)...)
	}
	return clip(open, r)
}

func clip(in []Range, r Range) []Range {
	var out []Range
	for _, x := range in {
		if !x.Overlaps(r) {
			continue
		}
		if x.Start.Before(r.Start) {
			x.Start = r.Start
		}
		if x.End.After(r.End) {
			x.End = r.End
		}
		out = append(out, x)
	}
	return out
}
