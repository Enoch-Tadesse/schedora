package booking

import (
	"testing"
	"time"

	"github.com/schedora/schedora/internal/domain/provider"
)

func TestComputePrice(t *testing.T) {
	percent := func(bp int64) provider.Policy {
		return provider.Policy{DepositType: provider.DepositPercent, DepositValue: bp}
	}
	tests := []struct {
		name    string
		service int64
		options []int64
		policy  provider.Policy
		want    Price
	}{
		{"no deposit", 50000, nil, provider.Policy{DepositType: provider.DepositNone},
			Price{50000, 0, 50000, 0, 50000}},
		{"options add to the total", 50000, []int64{10000, 2500}, provider.Policy{DepositType: provider.DepositNone},
			Price{50000, 12500, 62500, 0, 62500}},
		{"fixed deposit", 50000, []int64{10000}, provider.Policy{DepositType: provider.DepositFixed, DepositValue: 20000},
			Price{50000, 10000, 60000, 20000, 40000}},
		{"fixed deposit never exceeds the total", 5000, nil, provider.Policy{DepositType: provider.DepositFixed, DepositValue: 20000},
			Price{5000, 0, 5000, 5000, 0}},
		{"percent covers options too", 50000, []int64{10000}, percent(3000),
			Price{50000, 10000, 60000, 18000, 42000}},
		{"percent below half a birr rounds down", 10000, nil, percent(1049), // 1,049 santim
			Price{10000, 0, 10000, 1000, 9000}},
		{"percent at half a birr rounds up", 10000, nil, percent(1050), // 1,050 santim
			Price{10000, 0, 10000, 1100, 8900}},
		{"a fraction below half is not rounded twice", 33300, nil, percent(1500), // 4,995 santim
			Price{33300, 0, 33300, 5000, 28300}},
		{"1,049.95 santim stays below half", 20999, nil, percent(500),
			Price{20999, 0, 20999, 1000, 19999}},
		{"rounding up never exceeds a tiny total", 60, nil, percent(10000),
			Price{60, 0, 60, 60, 0}},
		{"free service", 0, nil, percent(5000), Price{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ComputePrice(tt.service, tt.options, tt.policy); got != tt.want {
				t.Errorf("ComputePrice = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestTerms(t *testing.T) {
	const response, deposit = 2 * time.Hour, 3 * time.Hour
	tests := []struct {
		name       string
		approval   bool
		deposit    bool
		wantHold   time.Duration
		wantStatus Status
	}{
		{"instant without deposit is confirmed", false, false, 0, Confirmed},
		{"approval waits for the response window", true, false, response, Pending},
		{"deposit waits for the deposit window", false, true, deposit, Pending},
		{"both wait for the shorter window", true, true, response, Pending},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			terms := Terms{ApprovalMode: tt.approval, DepositRequired: tt.deposit, ResponseWindow: response, DepositWindow: deposit}
			if got := terms.Hold(); got != tt.wantHold {
				t.Errorf("Hold = %v, want %v", got, tt.wantHold)
			}
			if got := terms.InitialStatus(); got != tt.wantStatus {
				t.Errorf("InitialStatus = %v, want %v", got, tt.wantStatus)
			}
		})
	}
}

func TestEffectiveStatus(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	before, after := now.Add(-time.Second), now.Add(time.Second)
	tests := []struct {
		name    string
		status  Status
		expires *time.Time
		want    Status
	}{
		{"pending before expiry", Pending, &after, Pending},
		{"pending exactly at expiry", Pending, &now, Expired},
		{"pending after expiry", Pending, &before, Expired},
		{"confirmed ignores an old expiry", Confirmed, &before, Confirmed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := EffectiveStatus(tt.status, tt.expires, now); got != tt.want {
				t.Errorf("EffectiveStatus = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPlanReminders(t *testing.T) {
	addis, err := time.LoadLocation("Africa/Addis_Ababa")
	if err != nil {
		t.Fatal(err)
	}
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, addis)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	quiet, err := ParseQuietHours("21:00", "07:00")
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		at      string
		skipped bool
	}
	tests := []struct {
		name     string
		start    string
		created  string
		h24, h2h want
	}{
		{"daytime", "2026-06-10 14:00", "2026-06-01 10:00",
			want{"2026-06-09 14:00", false}, want{"2026-06-10 12:00", false}},
		{"early start moves the 2 hour reminder to the evening before", "2026-06-10 08:30", "2026-06-01 10:00",
			want{"2026-06-09 08:30", false}, want{"2026-06-09 20:30", false}},
		{"late start moves the 24 hour reminder earlier the same evening", "2026-06-10 22:00", "2026-06-01 10:00",
			want{"2026-06-09 20:30", false}, want{"2026-06-10 20:00", false}},
		{"quiet hours end exactly at 07:00", "2026-06-10 09:00", "2026-06-01 10:00",
			want{"2026-06-09 09:00", false}, want{"2026-06-10 07:00", false}},
		{"quiet hours begin exactly at 21:00", "2026-06-10 23:00", "2026-06-01 10:00",
			want{"2026-06-09 20:30", false}, want{"2026-06-10 20:30", false}},
		{"booked within a day skips the 24 hour reminder", "2026-06-10 14:00", "2026-06-10 09:00",
			want{"2026-06-09 14:00", true}, want{"2026-06-10 12:00", false}},
		{"less than 10 minutes after booking is skipped", "2026-06-10 14:00", "2026-06-10 11:51",
			want{"2026-06-09 14:00", true}, want{"2026-06-10 12:00", true}},
		{"exactly 10 minutes after booking is sent", "2026-06-10 14:00", "2026-06-10 11:50",
			want{"2026-06-09 14:00", true}, want{"2026-06-10 12:00", false}},
		{"first of the month rolls back a month", "2026-07-01 08:00", "2026-06-01 10:00",
			want{"2026-06-30 08:00", false}, want{"2026-06-30 20:30", false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := PlanReminders(at(tt.start), at(tt.created), quiet, addis)
			if len(got) != 2 || got[0].Kind != Reminder24h || got[1].Kind != Reminder2h {
				t.Fatalf("PlanReminders = %+v", got)
			}
			for i, w := range []want{tt.h24, tt.h2h} {
				if !got[i].SendAt.Equal(at(w.at)) || got[i].Skipped != w.skipped {
					t.Errorf("%s = %s skipped %v, want %s skipped %v", got[i].Kind,
						got[i].SendAt.In(addis).Format("2006-01-02 15:04"), got[i].Skipped, w.at, w.skipped)
				}
			}
		})
	}
}

func TestParseQuietHours_RejectsBadValues(t *testing.T) {
	for _, bad := range [][2]string{{"9pm", "07:00"}, {"21:00", "24:30"}} {
		if _, err := ParseQuietHours(bad[0], bad[1]); err == nil {
			t.Errorf("ParseQuietHours(%q, %q) succeeded", bad[0], bad[1])
		}
	}
}

func TestQuietHours_WithinOneDayAndDisabled(t *testing.T) {
	noon := time.Date(2026, 6, 1, 12, 30, 0, 0, time.UTC)
	if began, ok := (QuietHours{StartMinute: 720, EndMinute: 780}).startOf(noon, time.UTC); !ok || began.Hour() != 12 || began.Minute() != 0 {
		t.Errorf("same-day period = %v %v", began, ok)
	}
	if _, ok := (QuietHours{StartMinute: 720, EndMinute: 780}).startOf(noon.Add(time.Hour), time.UTC); ok {
		t.Error("13:30 is inside 12:00 to 13:00")
	}
	if _, ok := (QuietHours{}).startOf(noon, time.UTC); ok {
		t.Error("an empty period is quiet")
	}
}

func TestCancellationCutoff(t *testing.T) {
	start := time.Date(2026, 6, 2, 9, 0, 0, 0, time.UTC)
	if got := CancellationCutoff(start, 24); !got.Equal(start.Add(-24 * time.Hour)) {
		t.Errorf("24 h cutoff = %v", got)
	}
	if got := CancellationCutoff(start, 0); !got.Equal(start) {
		t.Errorf("0 h cutoff = %v", got)
	}
}

func TestEndPending(t *testing.T) {
	tests := []struct{ payment, wantStatus, wantEntry string }{
		{PaymentNotRequired, PaymentNotRequired, ""},
		{PaymentAwaiting, PaymentReleased, EntryReleased},
		{PaymentPaid, PaymentRefundDue, EntryRefundDue},
		{PaymentWaived, PaymentWaived, ""},
	}
	for _, tt := range tests {
		if status, entry := EndPending(tt.payment); status != tt.wantStatus || entry != tt.wantEntry {
			t.Errorf("EndPending(%s) = %s, %q, want %s, %q", tt.payment, status, entry, tt.wantStatus, tt.wantEntry)
		}
	}
}

// Every minute of a day: a held push leaves exactly when quiet hours end.
func TestQuietHours_HoldUntil(t *testing.T) {
	t.Parallel()
	addis, err := time.LoadLocation("Africa/Addis_Ababa")
	if err != nil {
		t.Fatal(err)
	}
	night := QuietHours{StartMinute: 21 * 60, EndMinute: 7 * 60}
	midnight := time.Date(2026, 6, 10, 0, 0, 0, 0, addis)
	for m := range 24 * 60 {
		now := midnight.Add(time.Duration(m) * time.Minute)
		want := now
		switch {
		case m < 7*60:
			want = midnight.Add(7 * time.Hour)
		case m >= 21*60:
			want = midnight.Add(31 * time.Hour)
		}
		if got := night.HoldUntil(now, addis); !got.Equal(want) {
			t.Fatalf("HoldUntil(%s) = %s, want %s", now, got, want)
		}
	}
	if now := midnight.Add(time.Hour); !(QuietHours{}).HoldUntil(now, addis).Equal(now) {
		t.Error("equal start and end must mean no quiet hours")
	}
}

func TestDueReminder_Decide(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 6, 10, 9, 0, 0, 0, time.UTC)
	ok := DueReminder{Kind: Reminder24h, PlannedFor: start, Status: Confirmed, Start: start, HasAccount: true}
	for name, tt := range map[string]struct {
		change func(*DueReminder)
		before time.Duration
		want   string
	}{
		"on time":                  {func(*DueReminder) {}, 24 * time.Hour, ReminderQueued},
		"2 hours before":           {func(r *DueReminder) { r.Kind = Reminder2h }, 2 * time.Hour, ReminderQueued},
		"moved":                    {func(r *DueReminder) { r.Start = start.Add(time.Hour) }, 24 * time.Hour, ReminderCancelled},
		"cancelled":                {func(r *DueReminder) { r.Status = Cancelled }, 24 * time.Hour, ReminderCancelled},
		"still a request":          {func(r *DueReminder) { r.Status = Pending }, 24 * time.Hour, ReminderCancelled},
		"already started":          {func(r *DueReminder) { r.Kind = Reminder2h }, 0, ReminderCancelled},
		"a walk-in":                {func(r *DueReminder) { r.HasAccount = false }, 24 * time.Hour, ReminderSkipped},
		"as late as the other one": {func(*DueReminder) {}, 2 * time.Hour, ReminderSkipped},
	} {
		r := ok
		tt.change(&r)
		if got := r.Decide(start.Add(-tt.before)); got != tt.want {
			t.Errorf("%s = %s, want %s", name, got, tt.want)
		}
	}
}
