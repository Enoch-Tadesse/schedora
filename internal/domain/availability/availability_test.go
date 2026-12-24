package availability

import (
	"slices"
	"testing"
	"time"
)

func mustLoad(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	return loc
}

func hm(s string) int {
	t, err := time.Parse("15:04", s)
	if err != nil {
		panic(err)
	}
	return t.Hour()*60 + t.Minute()
}

func date(s string) Date {
	d, err := ParseDate(s)
	if err != nil {
		panic(err)
	}
	return d
}

func rule(id string, d Date, start, end string) Rule {
	return Rule{ID: id, Weekday: d.Weekday(), StartMinute: hm(start), EndMinute: hm(end), EffectiveFrom: d.AddDays(-30)}
}

// localStarts formats every slot start of every day as "YYYY-MM-DD HH:MM" in loc.
func localStarts(days []Day, loc *time.Location) []string {
	var out []string
	for _, d := range days {
		for _, s := range d.Slots {
			out = append(out, s.Start.In(loc).Format("2006-01-02 15:04"))
		}
	}
	return out
}

func at(loc *time.Location, s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
	if err != nil {
		panic(err)
	}
	return t
}

func seq(day, from, to string, step int) []string {
	var out []string
	for m := hm(from); m <= hm(to); m += step {
		out = append(out, day+" "+time.Date(0, 1, 1, m/60, m%60, 0, 0, time.UTC).Format("15:04"))
	}
	return out
}

func TestSlots(t *testing.T) {
	addis := mustLoad(t, "Africa/Addis_Ababa")
	d := date("2026-06-03") // a Wednesday
	next := d.AddDays(1)
	var allDay []Rule
	for i := range 7 {
		allDay = append(allDay, rule("open", d.AddDays(i), "06:00", "22:00"))
	}
	cut45 := Service{DurationMinutes: 45}

	tests := []struct {
		name  string
		cal   Calendar
		svc   Service
		from  Date
		days  int
		want  []string
		check func(t *testing.T, got []Day)
	}{
		{
			name: "one interval fits a 45 minute service on the 15 minute grid",
			cal:  Calendar{Location: addis, Opening: allDay, Rules: []Rule{rule("r1", d, "09:00", "12:00")}},
			svc:  cut45, from: d, days: 1,
			want: seq("2026-06-03", "09:00", "11:15", 15),
		},
		{
			name: "buffer after may not cross the end of the interval",
			cal:  Calendar{Location: addis, Opening: allDay, Rules: []Rule{rule("r1", d, "09:00", "10:00")}},
			svc:  Service{DurationMinutes: 30, BufferAfterMinutes: 10}, from: d, days: 1,
			want: []string{"2026-06-03 09:00", "2026-06-03 09:15"},
		},
		{
			name: "buffer before may not start before the interval",
			cal:  Calendar{Location: addis, Opening: allDay, Rules: []Rule{rule("r1", d, "09:00", "10:00")}},
			svc:  Service{DurationMinutes: 30, BufferBeforeMinutes: 10}, from: d, days: 1,
			want: []string{"2026-06-03 09:15", "2026-06-03 09:30"},
		},
		{
			name: "options add minutes",
			cal:  Calendar{Location: addis, Opening: allDay, Rules: []Rule{rule("r1", d, "09:00", "10:00")}},
			svc:  Service{DurationMinutes: 30, OptionMinutes: 15}, from: d, days: 1,
			want: []string{"2026-06-03 09:00", "2026-06-03 09:15"},
		},
		{
			name: "multiple intervals per day keep their own grid",
			cal: Calendar{Location: addis, Opening: allDay, Rules: []Rule{
				rule("r1", d, "09:00", "10:00"), rule("r2", d, "14:10", "15:10"),
			}},
			svc: cut45, from: d, days: 1,
			want: []string{"2026-06-03 09:00", "2026-06-03 09:15", "2026-06-03 14:10", "2026-06-03 14:25"},
		},
		{
			name: "adjacent rules merge into one interval",
			cal: Calendar{Location: addis, Opening: allDay, Rules: []Rule{
				rule("r1", d, "09:00", "09:30"), rule("r2", d, "09:30", "10:00"),
			}},
			svc: cut45, from: d, days: 1,
			want: []string{"2026-06-03 09:00", "2026-06-03 09:15"},
		},
		{
			name: "a break splits the interval and the afternoon grid starts at its end",
			cal: Calendar{
				Location: addis, Opening: allDay,
				Rules:  []Rule{rule("r1", d, "09:00", "11:00")},
				Breaks: []Break{{RuleID: "r1", StartMinute: hm("09:45"), EndMinute: hm("10:05")}},
			},
			svc: Service{DurationMinutes: 30}, from: d, days: 1,
			want: []string{"2026-06-03 09:00", "2026-06-03 09:15", "2026-06-03 10:05", "2026-06-03 10:20"},
		},
		{
			name: "opening hours limit staff hours",
			cal:  Calendar{Location: addis, Opening: []Rule{rule("open", d, "10:00", "11:00")}, Rules: []Rule{rule("r1", d, "08:00", "18:00")}},
			svc:  cut45, from: d, days: 1,
			want: []string{"2026-06-03 10:00", "2026-06-03 10:15"},
		},
		{
			name: "no opening hours means nothing is offered",
			cal:  Calendar{Location: addis, Rules: []Rule{rule("r1", d, "09:00", "12:00")}},
			svc:  cut45, from: d, days: 1,
			want: nil,
		},
		{
			name: "time off covering part of an interval",
			cal: Calendar{
				Location: addis, Opening: allDay,
				Rules:   []Rule{rule("r1", d, "09:00", "12:00")},
				TimeOff: []Range{{Start: at(addis, "2026-06-03 10:00"), End: at(addis, "2026-06-03 11:00")}},
			},
			svc: cut45, from: d, days: 1,
			want: []string{"2026-06-03 09:00", "2026-06-03 09:15", "2026-06-03 11:00", "2026-06-03 11:15"},
		},
		{
			name: "a holiday closure removes the whole day",
			cal: Calendar{
				Location: addis, Opening: allDay,
				Rules:   []Rule{rule("r1", d, "09:00", "12:00"), rule("r2", next, "09:00", "10:00")},
				TimeOff: []Range{{Start: at(addis, "2026-06-03 00:00"), End: at(addis, "2026-06-04 00:00")}},
			},
			svc: cut45, from: d, days: 2,
			want: []string{"2026-06-04 09:00", "2026-06-04 09:15"},
		},
		{
			name: "busy ranges block slots that overlap them",
			cal: Calendar{
				Location: addis, Opening: allDay,
				Rules: []Rule{rule("r1", d, "09:00", "11:00")},
				Busy:  []Range{{Start: at(addis, "2026-06-03 09:30"), End: at(addis, "2026-06-03 10:15")}},
			},
			svc: Service{DurationMinutes: 30}, from: d, days: 1,
			want: []string{"2026-06-03 09:00", "2026-06-03 10:15", "2026-06-03 10:30"},
		},
		{
			name: "back to back with a busy range is allowed",
			cal: Calendar{
				Location: addis, Opening: allDay,
				Rules: []Rule{rule("r1", d, "09:00", "10:00")},
				Busy:  []Range{{Start: at(addis, "2026-06-03 09:00"), End: at(addis, "2026-06-03 09:30")}},
			},
			svc: Service{DurationMinutes: 30}, from: d, days: 1,
			want: []string{"2026-06-03 09:30"},
		},
		{
			name: "rules outside their effective dates are ignored",
			cal: Calendar{Location: addis, Opening: allDay, Rules: []Rule{
				{ID: "old", Weekday: d.Weekday(), StartMinute: hm("09:00"), EndMinute: hm("10:00"), EffectiveFrom: d.AddDays(-14), EffectiveTo: ptr(d.AddDays(-1))},
				{ID: "future", Weekday: d.Weekday(), StartMinute: hm("13:00"), EndMinute: hm("14:00"), EffectiveFrom: d.AddDays(7)},
				{ID: "current", Weekday: d.Weekday(), StartMinute: hm("15:00"), EndMinute: hm("15:45"), EffectiveFrom: d, EffectiveTo: ptr(d)},
			}},
			svc: cut45, from: d, days: 1,
			want: []string{"2026-06-03 15:00"},
		},
		{
			name: "a rule on another weekday gives nothing",
			cal:  Calendar{Location: addis, Opening: allDay, Rules: []Rule{rule("r1", next, "09:00", "12:00")}},
			svc:  cut45, from: d, days: 1,
			want: nil,
		},
		{
			name: "a service longer than the interval is never offered",
			cal:  Calendar{Location: addis, Opening: allDay, Rules: []Rule{rule("r1", d, "09:00", "10:00")}},
			svc:  Service{DurationMinutes: 61}, from: d, days: 1,
			want: nil,
		},
		{
			name: "zero days returns nothing",
			cal:  Calendar{Location: addis, Opening: allDay, Rules: []Rule{rule("r1", d, "09:00", "10:00")}},
			svc:  cut45, from: d, days: 0,
			want: nil,
		},
		{
			name: "days are returned for each requested date even when empty",
			cal:  Calendar{Location: addis, Opening: allDay, Rules: []Rule{rule("r1", next, "09:00", "09:45")}},
			svc:  cut45, from: d, days: 3,
			want: []string{"2026-06-04 09:00"},
			check: func(t *testing.T, got []Day) {
				if len(got) != 3 || got[0].Date != d || got[2].Date != d.AddDays(2) || got[0].Slots == nil {
					t.Fatalf("days = %+v", got)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Slots(tc.cal, tc.svc, tc.from, tc.days)
			if s := localStarts(got, tc.cal.Location); !slices.Equal(s, tc.want) {
				t.Fatalf("starts\n got %v\nwant %v", s, tc.want)
			}
			if tc.check != nil {
				tc.check(t, got)
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }

// S05-AC2: an overnight shift 20:00 to 04:00 with a break 23:30 to 00:30
// yields slots on both sides of midnight and none inside the break.
func TestSlots_OvernightShiftWithBreakAcrossMidnight(t *testing.T) {
	addis := mustLoad(t, "Africa/Addis_Ababa")
	d := date("2026-06-05")
	cal := Calendar{
		Location: addis,
		Opening:  []Rule{rule("open", d, "18:00", "06:00")},
		Rules:    []Rule{rule("night", d, "20:00", "04:00")},
		Breaks:   []Break{{RuleID: "night", StartMinute: hm("23:30"), EndMinute: hm("00:30")}},
	}
	got := Slots(cal, Service{DurationMinutes: 30}, d, 2)

	want := append(seq("2026-06-05", "20:00", "23:00", 15), seq("2026-06-06", "00:30", "03:30", 15)...)
	if s := localStarts(got, addis); !slices.Equal(s, want) {
		t.Fatalf("starts\n got %v\nwant %v", s, want)
	}
	brk := Range{Start: at(addis, "2026-06-05 23:30"), End: at(addis, "2026-06-06 00:30")}
	for _, day := range got {
		for _, s := range day.Slots {
			if Range(s).Overlaps(brk) {
				t.Fatalf("slot %v overlaps the break", s.Start.In(addis))
			}
		}
	}
	if got[1].Date != d.AddDays(1) || len(got[1].Slots) == 0 {
		t.Fatalf("slots after midnight are not on the next local date: %+v", got[1])
	}
}

// A request that starts the day after an overnight shift still sees its tail.
func TestSlots_OvernightTailFromThePreviousDate(t *testing.T) {
	addis := mustLoad(t, "Africa/Addis_Ababa")
	d := date("2026-06-05")
	cal := Calendar{
		Location: addis,
		Opening:  []Rule{rule("open", d, "18:00", "06:00")},
		Rules:    []Rule{rule("night", d, "22:00", "01:00")},
	}
	got := Slots(cal, Service{DurationMinutes: 30}, d.AddDays(1), 1)
	want := []string{"2026-06-06 00:00", "2026-06-06 00:15", "2026-06-06 00:30"}
	if s := localStarts(got, addis); !slices.Equal(s, want) {
		t.Fatalf("starts\n got %v\nwant %v", s, want)
	}
}

// S05-AC1 / PRD AC-055: local times inside the spring-forward gap are not
// offered.
func TestSlots_DSTGapIsSkipped(t *testing.T) {
	berlin := mustLoad(t, "Europe/Berlin")
	d := date("2026-03-29") // 02:00 jumps to 03:00
	cal := Calendar{
		Location: berlin,
		Opening:  []Rule{rule("open", d, "00:00", "23:59")},
		Rules:    []Rule{rule("r1", d, "01:00", "05:00")},
	}
	got := Slots(cal, Service{DurationMinutes: 15}, d, 1)
	want := append(seq("2026-03-29", "01:00", "01:45", 15), seq("2026-03-29", "03:00", "04:45", 15)...)
	if s := localStarts(got, berlin); !slices.Equal(s, want) {
		t.Fatalf("starts\n got %v\nwant %v", s, want)
	}
	if first := got[0].Slots[4].Start; !first.Equal(time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC)) {
		t.Fatalf("03:00 CEST = %v, want 01:00Z", first.UTC())
	}
	// The interval is three real hours long; the last slot ends at 05:00 CEST.
	last := got[0].Slots[len(got[0].Slots)-1]
	if !last.End.Equal(time.Date(2026, 3, 29, 3, 0, 0, 0, time.UTC)) {
		t.Fatalf("last end = %v, want 03:00Z", last.End.UTC())
	}
}

// S05-AC1 / PRD AC-055: an ambiguous local time resolves to its first
// occurrence and is offered once.
func TestSlots_DSTOverlapResolvesToFirstOccurrence(t *testing.T) {
	berlin := mustLoad(t, "Europe/Berlin")
	d := date("2026-10-25") // 03:00 falls back to 02:00
	cal := Calendar{
		Location: berlin,
		Opening:  []Rule{rule("open", d, "00:00", "23:59")},
		Rules:    []Rule{rule("r1", d, "01:00", "04:00")},
	}
	got := Slots(cal, Service{DurationMinutes: 15}, d, 1)
	want := seq("2026-10-25", "01:00", "03:45", 15)
	if s := localStarts(got, berlin); !slices.Equal(s, want) {
		t.Fatalf("starts\n got %v\nwant %v", s, want)
	}
	var twoThirty time.Time
	for _, s := range got[0].Slots {
		if s.Start.In(berlin).Format("15:04") == "02:30" {
			twoThirty = s.Start
		}
	}
	if !twoThirty.Equal(time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC)) {
		t.Fatalf("02:30 = %v, want the first occurrence 00:30Z", twoThirty.UTC())
	}
	for _, s := range got[0].Slots {
		if s.Start.Equal(time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC)) {
			t.Fatal("the second occurrence of 02:30 is offered")
		}
	}
}

func TestWallResolve(t *testing.T) {
	berlin := mustLoad(t, "Europe/Berlin")
	addis := mustLoad(t, "Africa/Addis_Ababa")
	tests := []struct {
		name      string
		loc       *time.Location
		date      string
		minute    int
		want      time.Time
		wantExact bool
	}{
		{"no DST zone", addis, "2026-06-03", hm("09:00"), time.Date(2026, 6, 3, 6, 0, 0, 0, time.UTC), true},
		{"inside the gap moves to its end", berlin, "2026-03-29", hm("02:30"), time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC), false},
		{"start of the gap", berlin, "2026-03-29", hm("02:00"), time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC), false},
		{"just after the gap", berlin, "2026-03-29", hm("03:00"), time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC), true},
		{"just before the gap", berlin, "2026-03-29", hm("01:59"), time.Date(2026, 3, 29, 0, 59, 0, 0, time.UTC), true},
		{"overlap resolves to first", berlin, "2026-10-25", hm("02:15"), time.Date(2026, 10, 25, 0, 15, 0, 0, time.UTC), true},
		{"after the overlap", berlin, "2026-10-25", hm("03:00"), time.Date(2026, 10, 25, 2, 0, 0, 0, time.UTC), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, exact := wallOf(date(tc.date), tc.minute).resolve(tc.loc)
			if !got.Equal(tc.want) || exact != tc.wantExact {
				t.Fatalf("resolve = %v %v, want %v %v", got.UTC(), exact, tc.want, tc.wantExact)
			}
		})
	}
}

func TestWindow(t *testing.T) {
	now := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)
	base := Window{Now: now, MinNotice: 2 * time.Hour, MaxAdvance: 60 * 24 * time.Hour}
	approval := base
	approval.Hold = 2 * time.Hour
	approval.ApprovalCutoff = time.Hour

	tests := []struct {
		name  string
		w     Window
		start time.Time
		want  Rejection
	}{
		{"exactly at minimum notice", base, now.Add(2 * time.Hour), Accepted},
		{"one minute short of notice", base, now.Add(2*time.Hour - time.Minute), NoticeTooShort},
		{"zero notice allows now", Window{Now: now, MaxAdvance: time.Hour}, now, Accepted},
		{"exactly at maximum advance", base, now.Add(60 * 24 * time.Hour), Accepted},
		{"one minute beyond maximum advance", base, now.Add(60*24*time.Hour + time.Minute), BeyondMaxAdvance},
		{"approval with room to respond", approval, now.Add(3 * time.Hour), Accepted},
		{"approval exactly at the cutoff leaves no window", Window{Now: now, MaxAdvance: time.Hour * 24, Hold: time.Hour, ApprovalCutoff: time.Hour}, now.Add(time.Hour), PastApprovalCutoff},
		{"approval one minute after the cutoff", Window{Now: now, MaxAdvance: time.Hour * 24, Hold: time.Hour, ApprovalCutoff: time.Hour}, now.Add(time.Hour + time.Minute), Accepted},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.w.Check(tc.start); got != tc.want {
				t.Fatalf("Check = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWindow_ExpiresAt(t *testing.T) {
	now := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)
	w := Window{Now: now, Hold: 2 * time.Hour, ApprovalCutoff: time.Hour}
	if exp, ok := w.ExpiresAt(now.Add(10 * time.Hour)); !ok || !exp.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("far start: %v %v, want now+hold", exp, ok)
	}
	if exp, ok := w.ExpiresAt(now.Add(150 * time.Minute)); !ok || !exp.Equal(now.Add(90*time.Minute)) {
		t.Fatalf("near start: %v %v, want start-cutoff", exp, ok)
	}
	if _, ok := w.ExpiresAt(now.Add(30 * time.Minute)); ok {
		t.Fatal("start inside the cutoff must not leave a window")
	}
}

func TestWindow_Filter(t *testing.T) {
	now := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)
	w := Window{Now: now, MinNotice: time.Hour, MaxAdvance: 24 * time.Hour}
	slots := []Slot{{Start: now}, {Start: now.Add(time.Hour)}, {Start: now.Add(25 * time.Hour)}}
	got := w.Filter(slots)
	if len(got) != 1 || !got[0].Start.Equal(now.Add(time.Hour)) {
		t.Fatalf("Filter = %+v", got)
	}
}

func TestCombine(t *testing.T) {
	t0 := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)
	s := func(m int) Slot { return Slot{Start: t0.Add(minutes(m)), End: t0.Add(minutes(m + 30))} }
	got := Combine([]string{"stf_b", "stf_a"}, map[string][]Slot{
		"stf_a": {s(0), s(15)},
		"stf_b": {s(15), s(30)},
	})
	if len(got) != 3 {
		t.Fatalf("Combine = %+v", got)
	}
	if !got[0].Start.Equal(t0) || !slices.Equal(got[0].StaffIDs, []string{"stf_a"}) {
		t.Fatalf("first = %+v", got[0])
	}
	if !slices.Equal(got[1].StaffIDs, []string{"stf_b", "stf_a"}) {
		t.Fatalf("shared slot staff = %v, want the order given", got[1].StaffIDs)
	}
	if empty := Combine(nil, nil); empty == nil || len(empty) != 0 {
		t.Fatalf("empty Combine = %#v", empty)
	}
}

func TestCovers(t *testing.T) {
	addis := mustLoad(t, "Africa/Addis_Ababa")
	d := date("2026-06-05")
	cal := Calendar{
		Location: addis,
		Opening:  []Rule{rule("open", d, "18:00", "06:00")},
		Rules:    []Rule{rule("night", d, "20:00", "04:00")},
		Breaks:   []Break{{RuleID: "night", StartMinute: hm("23:30"), EndMinute: hm("00:30")}},
		TimeOff:  []Range{{Start: at(addis, "2026-06-06 02:00"), End: at(addis, "2026-06-06 02:30")}},
	}
	tests := []struct {
		name     string
		from, to string
		want     bool
	}{
		{"inside before midnight", "2026-06-05 20:00", "2026-06-05 21:00", true},
		{"inside after midnight", "2026-06-06 00:30", "2026-06-06 01:30", true},
		{"crossing the break", "2026-06-05 23:00", "2026-06-06 00:00", false},
		{"crossing time off", "2026-06-06 01:45", "2026-06-06 02:15", false},
		{"past the end", "2026-06-06 03:30", "2026-06-06 04:15", false},
		{"before the start", "2026-06-05 19:45", "2026-06-05 20:15", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Covers(cal, Range{Start: at(addis, tc.from), End: at(addis, tc.to)}); got != tc.want {
				t.Fatalf("Covers = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWorkingTime(t *testing.T) {
	addis := mustLoad(t, "Africa/Addis_Ababa")
	d := date("2026-06-05")
	cal := Calendar{
		Location: addis,
		Opening:  []Rule{rule("open", d, "18:00", "06:00")},
		Rules:    []Rule{rule("night", d, "20:00", "04:00")},
		Breaks:   []Break{{RuleID: "night", StartMinute: hm("23:30"), EndMinute: hm("00:30")}},
		TimeOff:  []Range{{Start: at(addis, "2026-06-06 02:00"), End: at(addis, "2026-06-06 02:30")}},
	}
	format := func(rs []Range) []string {
		out := []string{}
		for _, r := range rs {
			out = append(out, r.Start.In(addis).Format("02 15:04")+"-"+r.End.In(addis).Format("02 15:04"))
		}
		return out
	}
	tests := []struct {
		name string
		from string
		days int
		want []string
	}{
		{"cut at midnight", "2026-06-05", 1, []string{"05 20:00-05 23:30"}},
		{"the tail belongs to the next date", "2026-06-06", 1, []string{"06 00:30-06 02:00", "06 02:30-06 04:00"}},
		{"both dates", "2026-06-05", 2, []string{"05 20:00-05 23:30", "06 00:30-06 02:00", "06 02:30-06 04:00"}},
		{"day off", "2026-06-07", 1, []string{}},
		{"no days", "2026-06-05", 0, []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := format(WorkingTime(cal, date(tc.from), tc.days)); !slices.Equal(got, tc.want) {
				t.Fatalf("WorkingTime = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDate(t *testing.T) {
	d := date("2026-06-01")
	if d.Weekday() != 0 {
		t.Fatalf("2026-06-01 weekday = %d, want 0 (Monday)", d.Weekday())
	}
	if date("2026-06-07").Weekday() != 6 {
		t.Fatal("Sunday must be 6")
	}
	if got := d.AddDays(30).String(); got != "2026-07-01" {
		t.Fatalf("AddDays = %s", got)
	}
	if d.DaysUntil(date("2026-05-30")) != -2 || !d.After(date("2026-05-31")) || !d.Before(date("2026-06-02")) {
		t.Fatal("date comparisons are wrong")
	}
	if _, err := ParseDate("2026-02-30"); err == nil {
		t.Fatal("2026-02-30 must not parse")
	}
	if !(Date{}).IsZero() || d.IsZero() {
		t.Fatal("IsZero is wrong")
	}
	now := time.Date(2026, 6, 1, 22, 30, 0, 0, time.UTC) // 01:30 on 2 June in Addis Ababa
	if got := Today(now, mustLoad(t, "Africa/Addis_Ababa")); got != date("2026-06-02") {
		t.Fatalf("Today = %s", got)
	}
	if w := wallOf(date("1969-12-31"), 30); w.date() != date("1969-12-31") || w.minute() != 30 {
		t.Fatalf("negative wall = %s %d", w.date(), w.minute())
	}
}

func TestInterval_LocalStart(t *testing.T) {
	addis := mustLoad(t, "Africa/Addis_Ababa")
	d := date("2026-06-05")
	ivs := WorkingIntervals(Calendar{Location: addis, Opening: []Rule{rule("o", d, "08:00", "18:00")}, Rules: []Rule{rule("r", d, "09:30", "12:00")}}, d, 1)
	if len(ivs) != 1 {
		t.Fatalf("intervals = %+v", ivs)
	}
	if day, m := ivs[0].LocalStart(); day != d || m != hm("09:30") {
		t.Fatalf("LocalStart = %s %d", day, m)
	}
}
