package availability

import (
	"slices"
	"sort"
	"time"
)

// GridMinutes is the spacing of slot starts from each working interval's start.
const GridMinutes = 15

// Rule is one weekly working interval in local time (schedule_rules). An end
// at or before the start means the interval ends on the next local date.
type Rule struct {
	ID            string
	Weekday       int // 0 Monday to 6 Sunday
	StartMinute   int // minutes after local midnight, 0 to 1439
	EndMinute     int
	EffectiveFrom Date
	EffectiveTo   *Date // nil: open-ended
}

// Break is a pause inside a staff rule (schedule_breaks). In an overnight
// rule, times earlier than the rule's start belong to the next local date.
type Break struct {
	RuleID      string
	StartMinute int
	EndMinute   int
}

// Range is a half-open UTC range [Start, End).
type Range struct {
	Start time.Time
	End   time.Time
}

// Overlaps reports whether r and o share any instant.
func (r Range) Overlaps(o Range) bool { return r.Start.Before(o.End) && o.Start.Before(r.End) }

// Contains reports whether o lies inside r.
func (r Range) Contains(o Range) bool { return !o.Start.Before(r.Start) && !o.End.After(r.End) }

// Service is what a booking blocks on the staff calendar.
type Service struct {
	DurationMinutes     int
	OptionMinutes       int // sum of the chosen options' extra minutes
	BufferBeforeMinutes int
	BufferAfterMinutes  int
}

// Appointment returns the appointment range for a start time.
func (s Service) Appointment(start time.Time) Range {
	return Range{Start: start, End: start.Add(minutes(s.DurationMinutes + s.OptionMinutes))}
}

// StaffBlocked returns the staff blocked range: buffer before, appointment,
// buffer after.
func (s Service) StaffBlocked(start time.Time) Range {
	a := s.Appointment(start)
	return Range{Start: a.Start.Add(-minutes(s.BufferBeforeMinutes)), End: a.End.Add(minutes(s.BufferAfterMinutes))}
}

// Calendar is everything that shapes one staff member's time.
type Calendar struct {
	Location *time.Location
	// Opening is the provider's opening hours; staff time outside them is not
	// offered.
	Opening []Rule
	Rules   []Rule
	Breaks  []Break
	// TimeOff holds the staff member's and the provider-wide time off,
	// including holiday closures.
	TimeOff []Range
	// Busy holds the staff blocked ranges of active bookings. Pending
	// bookings past expires_at must already be left out.
	Busy []Range
}

// Slot is an offered appointment.
type Slot struct {
	Start time.Time
	End   time.Time
}

// Day is one local date's slots.
type Day struct {
	Date  Date
	Slots []Slot
}

// Slots returns the slots of one staff member for svc on days local dates
// starting at from. It does not apply notice, advance or approval cutoff:
// those depend on the clock and are applied with Window.
func Slots(cal Calendar, svc Service, from Date, days int) []Day {
	out := make([]Day, days)
	for i := range out {
		out[i] = Day{Date: from.AddDays(i), Slots: []Slot{}}
	}
	if days <= 0 || cal.Location == nil {
		return out
	}
	first := wallOf(from, 0)
	last := wallOf(from.AddDays(days), 0)
	for _, iv := range WorkingIntervals(cal, from, days) {
		free := subtract([]Range{iv.UTC}, cal.TimeOff)
		free = subtract(free, cal.Busy)
		if len(free) == 0 {
			continue
		}
		for t := iv.start; t < iv.end; t += GridMinutes {
			if t < first || t >= last {
				continue
			}
			start, exact := t.resolve(cal.Location)
			if !exact {
				continue // inside a DST gap
			}
			blocked := svc.StaffBlocked(start)
			if !fitsOne(free, blocked) {
				continue
			}
			idx := from.DaysUntil(t.date())
			a := svc.Appointment(start)
			out[idx].Slots = append(out[idx].Slots, Slot(a))
		}
	}
	for i := range out {
		sort.Slice(out[i].Slots, func(a, b int) bool { return out[i].Slots[a].Start.Before(out[i].Slots[b].Start) })
		out[i].Slots = slices.CompactFunc(out[i].Slots, func(a, b Slot) bool { return a.Start.Equal(b.Start) })
	}
	return out
}

// Interval is one working interval: staff rules intersected with opening
// hours, minus breaks. Slots start on the grid from its local start.
type Interval struct {
	start, end wall
	UTC        Range
}

// LocalStart returns the interval's local start date and minute.
func (iv Interval) LocalStart() (Date, int) { return iv.start.date(), iv.start.minute() }

// WorkingIntervals returns the intervals that touch the local dates
// [from, from+days), including overnight intervals that start the day before.
func WorkingIntervals(cal Calendar, from Date, days int) []Interval {
	if cal.Location == nil || days <= 0 {
		return nil
	}
	var staff, opening []span
	breaksBy := map[string][]Break{}
	for _, b := range cal.Breaks {
		breaksBy[b.RuleID] = append(breaksBy[b.RuleID], b)
	}
	for d := from.AddDays(-1); d.Before(from.AddDays(days)); d = d.AddDays(1) {
		for _, r := range cal.Rules {
			sp, ok := r.on(d)
			if !ok {
				continue
			}
			pieces := []span{sp}
			for _, b := range breaksBy[r.ID] {
				pieces = subtractSpan(pieces, r.breakOn(d, b))
			}
			staff = append(staff, pieces...)
		}
		for _, r := range cal.Opening {
			if sp, ok := r.on(d); ok {
				opening = append(opening, sp)
			}
		}
	}
	merged := mergeSpans(intersectSpans(mergeSpans(staff), mergeSpans(opening)))
	out := make([]Interval, 0, len(merged))
	for _, sp := range merged {
		s, _ := sp.start.resolve(cal.Location)
		e, _ := sp.end.resolve(cal.Location)
		if !s.Before(e) {
			continue
		}
		out = append(out, Interval{start: sp.start, end: sp.end, UTC: Range{Start: s, End: e}})
	}
	return out
}

// WorkingTime returns when a staff member works on the local dates
// [from, from+days): the working intervals minus time off, cut at the first and
// last midnight.
func WorkingTime(cal Calendar, from Date, days int) []Range {
	out := []Range{}
	if cal.Location == nil || days <= 0 {
		return out
	}
	first, _ := wallOf(from, 0).resolve(cal.Location)
	last, _ := wallOf(from.AddDays(days), 0).resolve(cal.Location)
	for _, iv := range WorkingIntervals(cal, from, days) {
		for _, r := range subtract([]Range{iv.UTC}, cal.TimeOff) {
			if r.Start.Before(first) {
				r.Start = first
			}
			if r.End.After(last) {
				r.End = last
			}
			if r.Start.Before(r.End) {
				out = append(out, r)
			}
		}
	}
	return out
}

// Covers reports whether blocked lies inside one working interval of cal and
// overlaps no time off. Booking (S06) uses it to validate a requested range.
func Covers(cal Calendar, blocked Range) bool {
	from := DateOf(blocked.Start.In(cal.Location)).AddDays(-1)
	days := from.DaysUntil(DateOf(blocked.End.In(cal.Location))) + 2
	for _, iv := range WorkingIntervals(cal, from, days) {
		if fitsOne(subtract([]Range{iv.UTC}, cal.TimeOff), blocked) {
			return true
		}
	}
	return false
}

// span is a half-open range on the wall-clock axis.
type span struct{ start, end wall }

// on returns the rule's interval starting on local date d.
func (r Rule) on(d Date) (span, bool) {
	if d.Weekday() != r.Weekday || d.Before(r.EffectiveFrom) {
		return span{}, false
	}
	if r.EffectiveTo != nil && d.After(*r.EffectiveTo) {
		return span{}, false
	}
	end := r.EndMinute
	if end <= r.StartMinute {
		end += MinutesPerDay
	}
	return span{start: wallOf(d, r.StartMinute), end: wallOf(d, end)}, true
}

// breakOn places a break inside the rule's interval that starts on d.
func (r Rule) breakOn(d Date, b Break) span {
	shift := func(m int) int {
		if m < r.StartMinute {
			return m + MinutesPerDay
		}
		return m
	}
	s, e := shift(b.StartMinute), shift(b.EndMinute)
	if e <= s {
		e += MinutesPerDay
	}
	return span{start: wallOf(d, s), end: wallOf(d, e)}
}

func mergeSpans(in []span) []span {
	if len(in) == 0 {
		return nil
	}
	s := slices.Clone(in)
	sort.Slice(s, func(i, j int) bool { return s[i].start < s[j].start })
	out := []span{s[0]}
	for _, x := range s[1:] {
		last := &out[len(out)-1]
		if x.start <= last.end {
			if x.end > last.end {
				last.end = x.end
			}
			continue
		}
		out = append(out, x)
	}
	return out
}

// intersectSpans intersects two merged, sorted lists.
func intersectSpans(a, b []span) []span {
	var out []span
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		s := max(a[i].start, b[j].start)
		e := min(a[i].end, b[j].end)
		if s < e {
			out = append(out, span{start: s, end: e})
		}
		if a[i].end < b[j].end {
			i++
		} else {
			j++
		}
	}
	return out
}

func subtractSpan(in []span, cut span) []span {
	var out []span
	for _, x := range in {
		if cut.end <= x.start || cut.start >= x.end {
			out = append(out, x)
			continue
		}
		if cut.start > x.start {
			out = append(out, span{start: x.start, end: cut.start})
		}
		if cut.end < x.end {
			out = append(out, span{start: cut.end, end: x.end})
		}
	}
	return out
}

// subtract removes every cut range from in.
func subtract(in, cuts []Range) []Range {
	out := in
	for _, c := range cuts {
		var next []Range
		for _, x := range out {
			if !x.Overlaps(c) {
				next = append(next, x)
				continue
			}
			if x.Start.Before(c.Start) {
				next = append(next, Range{Start: x.Start, End: c.Start})
			}
			if c.End.Before(x.End) {
				next = append(next, Range{Start: c.End, End: x.End})
			}
		}
		out = next
	}
	return out
}

func fitsOne(free []Range, r Range) bool {
	for _, f := range free {
		if f.Contains(r) {
			return true
		}
	}
	return false
}

func minutes(n int) time.Duration { return time.Duration(n) * time.Minute }
