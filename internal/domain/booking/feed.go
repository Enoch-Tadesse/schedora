package booking

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// PrivateFeedTitle replaces the service and name of a sensitive booking.
// Feeds usually end up in third-party calendars (TSP §6.3).
const PrivateFeedTitle = "Appointment (private)"

// FeedEvent is one booking in a staff calendar feed.
type FeedEvent struct {
	ID, ServiceName, AttendeeName string
	Sensitive                     bool
	Status                        Status
	Version                       int
	Start, End, UpdatedAt         time.Time
}

// title is the service with the attendee's first name, and nothing that
// identifies a sensitive appointment.
func (e FeedEvent) title() string {
	if e.Sensitive {
		return PrivateFeedTitle
	}
	if names := strings.Fields(e.AttendeeName); len(names) > 0 {
		return e.ServiceName + ", " + names[0]
	}
	return e.ServiceName
}

// Feed renders a staff calendar as RFC 5545 text.
func Feed(events []FeedEvent) string {
	const stamp = "20060102T150405Z"
	var b strings.Builder
	line := func(name, value string) { writeFolded(&b, name+":"+value) }
	line("BEGIN", "VCALENDAR")
	line("VERSION", "2.0")
	line("PRODID", "-//Schedora//Staff calendar//EN")
	line("CALSCALE", "GREGORIAN")
	line("METHOD", "PUBLISH")
	line("X-WR-CALNAME", "Schedora")
	for _, e := range events {
		status := "CONFIRMED"
		if e.Status == Pending {
			status = "TENTATIVE"
		}
		line("BEGIN", "VEVENT")
		line("UID", e.ID+"@schedora")
		line("SEQUENCE", strconv.Itoa(e.Version))
		line("DTSTAMP", e.UpdatedAt.UTC().Format(stamp))
		line("DTSTART", e.Start.UTC().Format(stamp))
		line("DTEND", e.End.UTC().Format(stamp))
		line("SUMMARY", escapeText(e.title()))
		line("STATUS", status)
		line("END", "VEVENT")
	}
	line("END", "VCALENDAR")
	return b.String()
}

var textEscaper = strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\r\n", `\n`, "\n", `\n`, "\r", `\n`)

func escapeText(s string) string { return textEscaper.Replace(s) }

// writeFolded writes one content line, folded at 75 octets without splitting a
// character (RFC 5545 §3.1).
func writeFolded(b *strings.Builder, s string) {
	limit := 75
	for len(s) > limit {
		cut := limit
		for !utf8.RuneStart(s[cut]) {
			cut--
		}
		b.WriteString(s[:cut] + "\r\n ")
		s = s[cut:]
		limit = 74 // the leading space counts
	}
	b.WriteString(s + "\r\n")
}
