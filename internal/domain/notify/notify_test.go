package notify

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

var addis = func() *time.Location {
	loc, err := time.LoadLocation("Africa/Addis_Ababa")
	if err != nil {
		panic(err)
	}
	return loc
}()

func facts() Facts {
	start := time.Date(2026, 6, 2, 10, 30, 0, 0, addis)
	return Facts{
		BookingID: "bkg_1", ProviderID: "prv_1", Service: "Haircut", Staff: "Hana", Provider: "Bole Salon", Customer: "Abebe",
		Landmark: "Behind the post office", SubCity: "Bole", Notes: "Ring the bell", Reason: "Power cut",
		Start: start, End: start.Add(time.Hour), Zone: addis, AnswerBy: start.Add(-20 * time.Hour),
		DisputeUntil: start.Add(48 * time.Hour), Now: start.Add(-24 * time.Hour), Device: "Chrome on Android",
	}
}

func TestRender_Wording(t *testing.T) {
	t.Parallel()
	for typ, want := range map[Type][2]string{
		BookingConfirmed:    {"Booking confirmed", "Haircut with Hana at Bole Salon, Tue, 2 Jun at 10:30 AM EAT. Behind the post office, Bole."},
		Reminder24h:         {"Appointment tomorrow at 10:30 AM EAT", "Haircut with Hana at Bole Salon, Tue, 2 Jun at 10:30 AM EAT. Behind the post office, Bole. Ring the bell."},
		BookingChanged:      {"Your booking has changed", "Now: Haircut with Hana at Bole Salon, Tue, 2 Jun at 10:30 AM EAT. Behind the post office, Bole. You can cancel without a penalty. Reason: Power cut."},
		ApprovalRequest:     {"Booking request", "Abebe: Haircut with Hana, Tue, 2 Jun at 10:30 AM EAT. Answer by Mon, 1 Jun at 2:30 PM EAT."},
		MarkedMissed:        {"You were marked as missed", "Haircut at Bole Salon, Tue, 2 Jun at 10:30 AM EAT. You can dispute this until Thu, 4 Jun at 10:30 AM EAT."},
		ReminderUndelivered: {"Reminder not delivered", "Abebe may not know about Haircut, Tue, 2 Jun at 10:30 AM EAT. Call to remind them."},
	} {
		if m := Render(typ, facts()); m.Title != want[0] || m.Body != want[1] {
			t.Errorf("%s = %q / %q", typ, m.Title, m.Body)
		}
	}
}

// Every message fits its column and follows the text rules, however long the
// names in it are.
func TestRender_EveryTypeFitsAndReadsWell(t *testing.T) {
	t.Parallel()
	long := facts()
	for _, s := range []*string{
		&long.Service, &long.Staff, &long.Provider, &long.Customer, &long.Landmark, &long.SubCity, &long.Notes, &long.Reason, &long.Device,
	} {
		*s = strings.Repeat("ሰላም ", 125)
	}
	path := regexp.MustCompile(`^/[a-z0-9_/?=&-]+$`)
	for _, typ := range Types {
		for name, f := range map[string]Facts{"short": facts(), "long": long} {
			for _, sensitive := range []bool{false, true} {
				f.Sensitive = sensitive
				m := Render(typ, f)
				if n := utf8.RuneCountInString(m.Title); n == 0 || n > MaxTitle {
					t.Errorf("%s %s: title has %d characters", typ, name, n)
				}
				if n := utf8.RuneCountInString(m.Body); n == 0 || n > MaxBody {
					t.Errorf("%s %s: body has %d characters", typ, name, n)
				}
				if strings.Contains(m.Title+m.Body, "!") || strings.Contains(m.Body, "  ") || strings.Contains(m.Body, "..") {
					t.Errorf("%s %s: %q / %q", typ, name, m.Title, m.Body)
				}
				if !path.MatchString(m.DeepLink) {
					t.Errorf("%s: deep link %q", typ, m.DeepLink)
				}
			}
		}
	}
}

// AC-035: nothing in a sensitive message says what the appointment is.
func TestRender_SensitiveNamesNothing(t *testing.T) {
	t.Parallel()
	f := facts()
	f.Sensitive = true
	for _, typ := range Types {
		if slices.Contains([]Type{NewSignIn, ApplicationApproved, ApplicationRejected}, typ) {
			continue // not about a booking
		}
		m := Render(typ, f)
		for _, secret := range []string{f.Service, f.Staff, f.Provider, f.Customer, f.Landmark, f.SubCity, f.Notes, f.Reason} {
			if strings.Contains(m.Title+" "+m.Body, secret) {
				t.Errorf("%s says %q: %q / %q", typ, secret, m.Title, m.Body)
			}
		}
	}
	if m := Render(Reminder2h, f); m.Body != "You have an appointment tomorrow at 10:30 AM EAT. Open the app for details." {
		t.Errorf("reminder = %q", m.Body)
	}
}

func TestRender_RelativeDayUsesTheBusinessZone(t *testing.T) {
	t.Parallel()
	f := facts()
	f.Start = time.Date(2026, 6, 2, 1, 0, 0, 0, addis) // still 1 June in UTC
	for now, want := range map[time.Time]string{
		time.Date(2026, 6, 1, 23, 0, 0, 0, addis): "Appointment tomorrow at 1:00 AM EAT",
		time.Date(2026, 6, 2, 0, 1, 0, 0, addis):  "Appointment today at 1:00 AM EAT",
		time.Date(2026, 5, 31, 1, 0, 0, 0, addis): "Appointment on Tue, 2 Jun at 1:00 AM EAT",
	} {
		f.Now = now
		if got := Render(Reminder24h, f).Title; got != want {
			t.Errorf("at %s = %q, want %q", now, got, want)
		}
	}
}

func TestClassify(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		status, attempt int
		want            Outcome
		wait            time.Duration
	}{
		{201, 1, Accepted, 0},
		{404, 1, Gone, 0},
		{410, 6, Gone, 0},
		{429, 1, Retry, time.Minute},
		{503, 2, Retry, 5 * time.Minute},
		{0, 3, Retry, 15 * time.Minute},
		{500, 4, Retry, 30 * time.Minute},
		{500, 5, Retry, time.Hour},
		{500, 6, Failed, 0},
		{413, 1, Failed, 0},
		{403, 1, Failed, 0},
	} {
		if got, wait := Classify(tt.status, tt.attempt); got != tt.want || wait != tt.wait {
			t.Errorf("Classify(%d, %d) = %s after %s, want %s after %s", tt.status, tt.attempt, got, wait, tt.want, tt.wait)
		}
	}
}

func TestTTL(t *testing.T) {
	t.Parallel()
	start := facts().Start
	for _, tt := range []struct {
		typ  Type
		now  time.Time
		want time.Duration
	}{
		{Reminder2h, start.Add(-2 * time.Hour), 2 * time.Hour},
		{Reminder2h, start, 0},
		{Reminder2h, start.Add(time.Minute), 0},
		{BookingConfirmed, start.Add(-time.Hour), 24 * time.Hour},
	} {
		if got := TTL(tt.typ, start, tt.now); got != tt.want {
			t.Errorf("TTL(%s, %s) = %s, want %s", tt.typ, tt.now, got, tt.want)
		}
	}
}
