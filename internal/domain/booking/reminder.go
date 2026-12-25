package booking

import (
	"fmt"
	"time"
)

// ReminderKind is how long before the start a reminder is planned.
type ReminderKind string

// Reminder kinds.
const (
	Reminder24h ReminderKind = "h24"
	Reminder2h  ReminderKind = "h2"
)

const (
	// quietLead moves a reminder this long before quiet hours begin: 20:30 for
	// the default 21:00.
	quietLead = 30 * time.Minute
	// reminderMinGap is the shortest useful time between booking and reminder;
	// anything sooner is covered by the confirmation.
	reminderMinGap = 10 * time.Minute
)

// QuietHours is a daily local interval without pushes, in minutes from
// midnight. It may cross midnight.
type QuietHours struct {
	StartMinute int
	EndMinute   int
}

// ParseQuietHours reads "HH:MM" settings.
func ParseQuietHours(start, end string) (QuietHours, error) {
	s, err := time.Parse("15:04", start)
	if err != nil {
		return QuietHours{}, fmt.Errorf("quiet hours start %q: %w", start, err)
	}
	e, err := time.Parse("15:04", end)
	if err != nil {
		return QuietHours{}, fmt.Errorf("quiet hours end %q: %w", end, err)
	}
	return QuietHours{StartMinute: s.Hour()*60 + s.Minute(), EndMinute: e.Hour()*60 + e.Minute()}, nil
}

// startOf returns when the quiet period containing t began, or ok = false when
// t is outside quiet hours.
func (q QuietHours) startOf(t time.Time, loc *time.Location) (time.Time, bool) {
	l := t.In(loc)
	m := l.Hour()*60 + l.Minute()
	day := l.Day()
	switch {
	case q.StartMinute == q.EndMinute:
		return time.Time{}, false
	case q.StartMinute < q.EndMinute:
		if m < q.StartMinute || m >= q.EndMinute {
			return time.Time{}, false
		}
	case m < q.EndMinute:
		day-- // the period began the evening before
	case m < q.StartMinute:
		return time.Time{}, false
	}
	return time.Date(l.Year(), l.Month(), day, q.StartMinute/60, q.StartMinute%60, 0, 0, loc), true
}

// HoldUntil returns when a push that must not disturb anyone may be sent: now,
// or the end of the quiet period that now falls into.
func (q QuietHours) HoldUntil(now time.Time, loc *time.Location) time.Time {
	began, quiet := q.startOf(now, loc)
	if !quiet {
		return now
	}
	day := began.Day()
	if q.EndMinute < q.StartMinute {
		day++
	}
	return time.Date(began.Year(), began.Month(), day, q.EndMinute/60, q.EndMinute%60, 0, 0, loc)
}

// PlannedReminder is a reminder row to write with a booking.
type PlannedReminder struct {
	Kind   ReminderKind
	SendAt time.Time
	// Skipped marks a reminder that would come before, or right after, the
	// booking itself.
	Skipped bool
}

// PlanReminders plans the 24 hour and 2 hour reminders of an appointment. A
// reminder inside quiet hours moves to 30 minutes before that quiet period
// began (TSP §5.9).
func PlanReminders(start, createdAt time.Time, q QuietHours, loc *time.Location) []PlannedReminder {
	out := make([]PlannedReminder, 0, 2)
	for _, r := range []struct {
		kind ReminderKind
		lead time.Duration
	}{{Reminder24h, 24 * time.Hour}, {Reminder2h, 2 * time.Hour}} {
		at := start.Add(-r.lead)
		if began, quiet := q.startOf(at, loc); quiet {
			at = began.Add(-quietLead)
		}
		out = append(out, PlannedReminder{
			Kind: r.kind, SendAt: at.UTC(), Skipped: at.Before(createdAt.Add(reminderMinGap)),
		})
	}
	return out
}

// Reminder states that a due reminder can get.
const (
	ReminderQueued    = "queued"
	ReminderSkipped   = "skipped"
	ReminderCancelled = "cancelled"
)

// DueReminder is a reminder whose time has come, with its booking as it is
// now.
type DueReminder struct {
	Kind       ReminderKind
	PlannedFor time.Time
	Status     Status
	Start      time.Time
	HasAccount bool
}

// Decide says what becomes of the reminder: it is sent only for a confirmed
// booking that still starts at the planned time and has not begun. A booking
// without an account has nobody to remind, and a 24 hour reminder that is so
// late that the 2 hour one is due as well adds nothing.
func (r DueReminder) Decide(now time.Time) string {
	switch {
	case r.Status != Confirmed || !r.Start.Equal(r.PlannedFor) || !now.Before(r.Start):
		return ReminderCancelled
	case !r.HasAccount || (r.Kind == Reminder24h && !now.Before(r.Start.Add(-2*time.Hour))):
		return ReminderSkipped
	}
	return ReminderQueued
}
