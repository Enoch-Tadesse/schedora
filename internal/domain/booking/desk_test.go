package booking

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestCheckDeskTime(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		start time.Duration
		ok    bool
	}{
		{"already in the chair", -30 * time.Minute, true},
		{"over at this instant", -time.Hour, false},
		{"over", -2 * time.Hour, false},
		{"now", 0, true},
		{"exactly 366 days ahead", 366 * 24 * time.Hour, true},
		{"further ahead", 366*24*time.Hour + time.Minute, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start := now.Add(tt.start)
			if got := CheckDeskTime(start, start.Add(time.Hour), now); (got == "") != tt.ok {
				t.Fatalf("CheckDeskTime = %q, want ok %v", got, tt.ok)
			}
		})
	}
}

func TestFeed(t *testing.T) {
	start := time.Date(2026, 6, 2, 7, 0, 0, 0, time.UTC)
	event := FeedEvent{
		ID: "bkg_1", ServiceName: "Cut, wash; dry", AttendeeName: "Selam Tesfaye", Status: Confirmed, Version: 3,
		Start: start, End: start.Add(time.Hour), UpdatedAt: start.Add(-time.Hour),
	}
	pending := event
	pending.Status = Pending
	private := event
	private.Sensitive = true

	got := Feed([]FeedEvent{event})
	for _, want := range []string{
		"BEGIN:VCALENDAR\r\nVERSION:2.0\r\n", "UID:bkg_1@schedora\r\n", "SEQUENCE:3\r\n",
		"DTSTAMP:20260602T060000Z\r\n", "DTSTART:20260602T070000Z\r\n", "DTEND:20260602T080000Z\r\n",
		`SUMMARY:Cut\, wash\; dry\, Selam` + "\r\n", "STATUS:CONFIRMED\r\n", "END:VCALENDAR\r\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("feed lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Tesfaye") {
		t.Error("feed shows the family name")
	}
	if !strings.Contains(Feed([]FeedEvent{pending}), "STATUS:TENTATIVE\r\n") {
		t.Error("a request is not tentative")
	}
	secret := Feed([]FeedEvent{private})
	if !strings.Contains(secret, "SUMMARY:Appointment (private)\r\n") || strings.Contains(secret, "Selam") || strings.Contains(secret, "wash") {
		t.Errorf("sensitive booking leaks:\n%s", secret)
	}
	if empty := Feed(nil); !strings.HasPrefix(empty, "BEGIN:VCALENDAR") || strings.Contains(empty, "VEVENT") {
		t.Errorf("empty feed = %q", empty)
	}
}

func TestFeed_FoldsLongLinesBetweenCharacters(t *testing.T) {
	name := strings.Repeat("ፀጉር ማስተካከል ", 12)
	got := Feed([]FeedEvent{{ID: "bkg_1", ServiceName: name, Status: Confirmed}})
	for _, line := range strings.Split(got, "\r\n") {
		if len(line) > 75 {
			t.Errorf("line of %d octets", len(line))
		}
		if !utf8.ValidString(line) {
			t.Errorf("line splits a character: %q", line)
		}
	}
	if !strings.Contains(strings.ReplaceAll(got, "\r\n ", ""), "SUMMARY:"+name) {
		t.Error("unfolding does not restore the text")
	}
}
