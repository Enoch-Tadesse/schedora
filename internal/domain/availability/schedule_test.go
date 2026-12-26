package availability

import (
	"testing"
	"time"
)

func TestCheckWeek(t *testing.T) {
	t.Parallel()
	h := func(n int) int { return n * 60 }
	tests := map[string]struct {
		week []WeeklyInterval
		bad  int
	}{
		"empty":                          {nil, -1},
		"two intervals that touch":       {[]WeeklyInterval{{0, h(9), h(12)}, {0, h(12), h(17)}}, -1},
		"overlap on one day":             {[]WeeklyInterval{{0, h(9), h(12)}, {0, h(11), h(17)}}, 1},
		"same hours on two days":         {[]WeeklyInterval{{0, h(9), h(12)}, {1, h(9), h(12)}}, -1},
		"overnight into the next day":    {[]WeeklyInterval{{0, h(20), h(4)}, {1, h(3), h(10)}}, 1},
		"overnight touches the next day": {[]WeeklyInterval{{0, h(20), h(4)}, {1, h(4), h(10)}}, -1},
		"sunday night into monday":       {[]WeeklyInterval{{0, h(1), h(5)}, {6, h(22), h(2)}}, 1},
		"until midnight":                 {[]WeeklyInterval{{6, h(18), 0}, {0, 0, h(4)}}, -1},
		"no length":                      {[]WeeklyInterval{{2, h(9), h(9)}}, 0},
		"no such weekday":                {[]WeeklyInterval{{7, h(9), h(10)}}, 0},
	}
	for name, tc := range tests {
		if got, why := CheckWeek(tc.week); got != tc.bad || (why == "") != (tc.bad < 0) {
			t.Errorf("%s: got %d %q, want %d", name, got, why, tc.bad)
		}
	}
}

func TestCheckBreaks(t *testing.T) {
	t.Parallel()
	day := Rule{ID: "r", StartMinute: 9 * 60, EndMinute: 17 * 60}
	night := Rule{ID: "r", StartMinute: 20 * 60, EndMinute: 4 * 60}
	b := func(from, to int) Break { return Break{RuleID: "r", StartMinute: from, EndMinute: to} }
	tests := map[string]struct {
		rule   Rule
		breaks []Break
		bad    int
	}{
		"lunch":                      {day, []Break{b(12*60, 13*60)}, -1},
		"at both ends":               {day, []Break{b(9*60, 10*60), b(16*60, 17*60)}, -1},
		"before opening":             {day, []Break{b(8*60, 10*60)}, 0},
		"after closing":              {day, []Break{b(16*60, 18*60)}, 0},
		"overlapping":                {day, []Break{b(12*60, 13*60), b(12*60+30, 14*60)}, 1},
		"across midnight (TSP §3.2)": {night, []Break{b(23*60+30, 30)}, -1},
		"after midnight":             {night, []Break{b(2*60, 3*60)}, -1},
		"past the end of the night":  {night, []Break{b(3*60, 5*60)}, 0},
		"no length":                  {day, []Break{b(12*60, 12*60)}, 0},
	}
	for name, tc := range tests {
		if got, _ := CheckBreaks(tc.rule, tc.breaks); got != tc.bad {
			t.Errorf("%s: got %d, want %d", name, got, tc.bad)
		}
	}
}

func TestCarryBreaks(t *testing.T) {
	t.Parallel()
	old := []Rule{
		{ID: "mon", Weekday: 0, StartMinute: 9 * 60, EndMinute: 17 * 60},
		{ID: "tue", Weekday: 1, StartMinute: 9 * 60, EndMinute: 17 * 60},
	}
	breaks := []Break{{"mon", 12 * 60, 13 * 60}, {"mon", 16 * 60, 16*60 + 15}, {"tue", 10 * 60, 11 * 60}}
	got := CarryBreaks(Rule{ID: "new", Weekday: 0, StartMinute: 10 * 60, EndMinute: 15 * 60}, old, breaks)
	if len(got) != 1 || got[0] != (Break{"new", 12 * 60, 13 * 60}) {
		t.Fatalf("carried %v, want lunch only", got)
	}
}

func TestLoses(t *testing.T) {
	t.Parallel()
	loc := time.UTC
	from := Date{2026, time.June, 1} // a Monday
	at := func(h, m int) time.Time { return time.Date(2026, 6, 1, h, m, 0, 0, loc) }
	hours := func(start, end int, off ...Range) Calendar {
		return Calendar{
			Location: loc, TimeOff: off,
			Opening: []Rule{{ID: "o", Weekday: 0, StartMinute: 0, EndMinute: 0, EffectiveFrom: from}},
			Rules:   []Rule{{ID: "r", Weekday: 0, StartMinute: start * 60, EndMinute: end * 60, EffectiveFrom: from}},
		}
	}
	withBreak := hours(9, 17)
	withBreak.Breaks = []Break{{"r", 12 * 60, 13 * 60}}
	tests := map[string]struct {
		before, after Calendar
		blocked       Range
		want          bool
	}{
		"nothing changes":                  {hours(9, 17), hours(9, 17), Range{at(10, 0), at(11, 0)}, false},
		"shorter day, still inside":        {hours(9, 17), hours(9, 12), Range{at(11, 0), at(12, 0)}, false},
		"shorter day cuts the cleanup":     {hours(9, 17), hours(9, 12), Range{at(11, 0), at(12, 10)}, true},
		"new break":                        {hours(9, 17), withBreak, Range{at(11, 30), at(12, 30)}, true},
		"new break, booking until it":      {hours(9, 17), withBreak, Range{at(11, 0), at(12, 0)}, false},
		"after hours before and after":     {hours(9, 17), hours(9, 16), Range{at(18, 0), at(19, 0)}, false},
		"partly after hours, loses more":   {hours(9, 17), hours(9, 16), Range{at(15, 30), at(18, 0)}, true},
		"leave over an after hours one":    {hours(9, 17), hours(9, 17, Range{at(0, 0), at(23, 0)}), Range{at(18, 0), at(19, 0)}, true},
		"already on leave":                 {hours(9, 17, Range{at(0, 0), at(23, 0)}), hours(9, 12, Range{at(0, 0), at(23, 0)}), Range{at(14, 0), at(15, 0)}, false},
		"leave ends where it starts":       {hours(9, 17), hours(9, 17, Range{at(9, 0), at(10, 0)}), Range{at(10, 0), at(11, 0)}, false},
		"longer day":                       {hours(9, 12), hours(9, 17), Range{at(11, 30), at(12, 30)}, false},
		"hours moved around the old break": {withBreak, hours(9, 17), Range{at(11, 0), at(12, 0)}, false},
	}
	for name, tc := range tests {
		if got := Loses(tc.before, tc.after, tc.blocked); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}
