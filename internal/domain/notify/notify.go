// Package notify holds the notification catalog and delivery rules: which
// messages exist, what they say and where they lead (TSP §5.9, UFS §7).
package notify

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Limits of a stored notification (TSP §3.2).
const (
	MaxTitle = 65
	MaxBody  = 240

	maxName  = 40
	maxPlace = 60
)

// Type names a message. It is part of the push tag, so two messages of one
// type about one booking replace each other on a device.
type Type string

// The catalog.
const (
	BookingConfirmed  Type = "booking_confirmed"
	RequestDeclined   Type = "request_declined"
	RequestExpired    Type = "request_expired"
	DepositDue        Type = "deposit_due" // approved, but not booked until it is paid
	DepositExpired    Type = "deposit_expired"
	Reminder24h       Type = "reminder_24h"
	Reminder2h        Type = "reminder_2h"
	BookingMoved      Type = "booking_moved"     // by the customer
	BookingChanged    Type = "booking_changed"   // by the business: time, staff or place
	BookingShortened  Type = "booking_shortened" // late arrival
	BookingCancelled  Type = "booking_cancelled" // by the business
	MarkedMissed      Type = "marked_missed"
	LateCancelPenalty Type = "late_cancel_penalty"
	DisputeDecided    Type = "dispute_decided"
	ReportDecided     Type = "report_decided"

	NewBooking          Type = "new_booking"
	ApprovalRequest     Type = "approval_request"
	CustomerCancelled   Type = "customer_cancelled"
	CustomerMoved       Type = "customer_moved"
	ProblemReported     Type = "problem_reported"
	ReminderUndelivered Type = "reminder_undelivered"

	ApplicationApproved Type = "application_approved"
	ApplicationRejected Type = "application_rejected"

	NewSignIn Type = "new_sign_in"
)

// Types lists the catalog.
var Types = []Type{
	BookingConfirmed, RequestDeclined, RequestExpired, DepositDue, DepositExpired, Reminder24h, Reminder2h, BookingMoved, BookingChanged,
	BookingShortened, BookingCancelled, MarkedMissed, LateCancelPenalty, DisputeDecided, ReportDecided,
	NewBooking, ApprovalRequest, CustomerCancelled, CustomerMoved, ProblemReported, ReminderUndelivered,
	ApplicationApproved, ApplicationRejected, NewSignIn,
}

// forBusiness are the types that members of the business receive.
var forBusiness = []Type{NewBooking, ApprovalRequest, CustomerCancelled, CustomerMoved, ProblemReported, ReminderUndelivered}

// urgent types ignore quiet hours. Reminders are planned around quiet hours
// already, so their pushes must not be held a second time.
var urgent = []Type{
	Reminder24h, Reminder2h, BookingChanged, BookingShortened, BookingCancelled, DepositDue, ApprovalRequest, NewSignIn,
}

// Urgent reports whether t ignores quiet hours.
func (t Type) Urgent() bool { return slices.Contains(urgent, t) }

// IsReminder reports whether t is an appointment reminder.
func (t Type) IsReminder() bool { return t == Reminder24h || t == Reminder2h }

// CarriesLink reports whether the push of t opens the booking without a
// sign-in (UFS §7).
func (t Type) CarriesLink() bool { return t.IsReminder() || t == BookingChanged }

// Facts is what a message may say about a booking. All of it is read when the
// message is written, so it describes the booking as it is now.
type Facts struct {
	BookingID  string
	ProviderID string
	// Sensitive hides the business, service, person and place (US-009).
	Sensitive bool

	Service  string
	Staff    string
	Provider string
	Customer string
	Landmark string
	SubCity  string
	Notes    string
	Reason   string

	Start, End time.Time
	Zone       *time.Location
	// AnswerBy is when an unanswered request expires.
	AnswerBy time.Time
	// DisputeUntil is when a penalty becomes final.
	DisputeUntil time.Time
	Now          time.Time

	// Device describes a new sign-in.
	Device string
	// Missing is what a rejected application lacks.
	Missing []string
}

// Message is a rendered notification.
type Message struct {
	Type     Type
	Title    string
	Body     string
	DeepLink string
	Urgent   bool
}

// Render writes the message of type t.
func Render(t Type, f Facts) Message {
	title, body := plain(t, f)
	if f.Sensitive {
		title, body = discreet(t, f)
	}
	return Message{Type: t, Title: fit(title, MaxTitle), Body: fit(body, MaxBody), DeepLink: link(t, f), Urgent: t.Urgent()}
}

func link(t Type, f Facts) string {
	business := "?business=" + f.ProviderID
	switch t {
	case NewSignIn:
		return "/account/devices"
	case ApplicationApproved:
		return "/business/setup" + business
	case ApplicationRejected:
		return "/business/application" + business
	case ApprovalRequest:
		return "/business/requests" + business
	case ReminderUndelivered:
		return "/business/notifications/failed" + business
	}
	if slices.Contains(forBusiness, t) {
		return "/business/calendar" + business + "&date=" + f.Start.In(f.Zone).Format(time.DateOnly) + "&booking=" + f.BookingID
	}
	return "/bookings/" + f.BookingID
}

func plain(t Type, f Facts) (title, body string) {
	switch t { // not about a booking: there is no time, and no zone
	case ApplicationApproved:
		return "Your business is approved", cut(f.Provider, maxName) + " is now in search and can take bookings."
	case ApplicationRejected:
		missing := ""
		if len(f.Missing) > 0 {
			missing = "Missing: " + strings.Join(f.Missing, ", ") + "."
		}
		return "Your application needs changes", sentences(missing, f.reason())
	case NewSignIn:
		return "New sign-in to your account", "Signed in from " + cut(f.Device, maxPlace) + ". If this was not you, sign that device out."
	}
	service, staff, provider, customer := cut(f.Service, maxName), cut(f.Staff, maxName), cut(f.Provider, maxName), cut(f.Customer, maxName)
	when := f.when(f.Start)
	what := service + " with " + staff + " at " + provider + ", " + when + "."
	switch t {
	case BookingConfirmed:
		return "Booking confirmed", sentences(what, f.place())
	case RequestDeclined:
		return "Request declined", sentences(provider+" declined "+service+", "+when+".", f.reason())
	case RequestExpired:
		return "Request expired", provider + " did not answer in time: " + service + ", " + when + ". Nothing is booked."
	case DepositDue:
		return "Request approved, deposit needed", sentences(provider+" approved "+service+", "+when+".", "Pay the deposit by "+f.when(f.AnswerBy)+" to keep it.")
	case DepositExpired:
		return "Booking expired", "The deposit was not confirmed in time: " + service + " at " + provider + ", " + when + ". Nothing is booked."
	case Reminder24h, Reminder2h:
		return "Appointment " + f.relative(), sentences(what, f.place(), stop(cut(f.Notes, maxPlace)))
	case BookingMoved:
		return "Booking moved", sentences("New time: "+what, f.place())
	case BookingChanged:
		return "Your booking has changed", sentences("Now: "+what, f.place(), "You can cancel without a penalty.", f.reason())
	case BookingShortened:
		return "Your appointment ends earlier", sentences(service+" at "+provider+" now ends at "+f.clock(f.End)+".", f.reason())
	case BookingCancelled:
		return "Booking cancelled by the business", sentences(provider+" cancelled "+service+", "+when+".", f.reason())
	case MarkedMissed:
		return "You were marked as missed", sentences(service+" at "+provider+", "+when+".", f.dispute())
	case LateCancelPenalty:
		return "Late cancellation", sentences("You cancelled "+service+" at "+provider+" after the free period.", f.dispute())
	case DisputeDecided:
		return "Your dispute is decided", service + " at " + provider + ", " + when + ". Open the booking to see the decision."
	case ReportDecided:
		return "Your report is decided", service + " at " + provider + ", " + when + ". Open the booking to see the decision."
	case NewBooking:
		return "New booking", customer + ": " + service + " with " + staff + ", " + when + "."
	case ApprovalRequest:
		return "Booking request", customer + ": " + service + " with " + staff + ", " + when + ". Answer by " + f.when(f.AnswerBy) + "."
	case CustomerCancelled:
		return "Booking cancelled", sentences(customer+" cancelled "+service+" with "+staff+", "+when+".", f.reason())
	case CustomerMoved:
		return "Booking moved", customer + " moved " + service + " with " + staff + " to " + when + "."
	case ProblemReported:
		return "Problem reported", customer + " reported a problem with " + service + ", " + when + "."
	case ReminderUndelivered:
		return "Reminder not delivered", customer + " may not know about " + service + ", " + when + ". Call to remind them."
	}
	return "", ""
}

// discreet says that something happened to an appointment and when, nothing
// about what or where.
func discreet(t Type, f Facts) (title, body string) {
	const open = "Open the app for details."
	switch t {
	case Reminder24h, Reminder2h:
		return "Appointment reminder", "You have an appointment " + f.relative() + ". " + open
	case RequestDeclined, RequestExpired:
		return "Appointment request", "Your request was not accepted. " + open
	case DepositDue:
		return "Deposit needed", "Your appointment on " + f.when(f.Start) + " needs a deposit by " + f.when(f.AnswerBy) + ". " + open
	case DepositExpired:
		return "Appointment expired", "The deposit for " + f.when(f.Start) + " was not confirmed in time. " + open
	case BookingConfirmed:
		return "Appointment confirmed", "Your appointment is " + f.when(f.Start) + ". " + open
	case BookingCancelled:
		return "Appointment cancelled", "Your appointment on " + f.when(f.Start) + " was cancelled. " + open
	case ApprovalRequest:
		return "Booking request", "A request for " + f.when(f.Start) + ". Answer by " + f.when(f.AnswerBy) + ". " + open
	case NewBooking:
		return "New booking", "A booking for " + f.when(f.Start) + ". " + open
	case CustomerCancelled:
		return "Booking cancelled", "The booking for " + f.when(f.Start) + " was cancelled. " + open
	case ReminderUndelivered:
		return "Reminder not delivered", "The reminder for " + f.when(f.Start) + " did not arrive. " + open
	case NewSignIn, ApplicationApproved, ApplicationRejected:
		return plain(t, f)
	}
	return "Appointment update", "Your appointment on " + f.when(f.Start) + " has an update. " + open
}

func (f Facts) when(t time.Time) string {
	return t.In(f.Zone).Format("Mon, 2 Jan at 3:04 PM MST")
}

func (f Facts) clock(t time.Time) string { return t.In(f.Zone).Format("3:04 PM MST") }

// relative says today or tomorrow where that is true in the business's zone.
func (f Facts) relative() string {
	start, now := f.Start.In(f.Zone), f.Now.In(f.Zone)
	day := func(t time.Time) string { return t.Format(time.DateOnly) }
	switch day(start) {
	case day(now):
		return "today at " + f.clock(f.Start)
	case day(now.AddDate(0, 0, 1)):
		return "tomorrow at " + f.clock(f.Start)
	}
	return "on " + f.when(f.Start)
}

func (f Facts) place() string {
	return stop(strings.TrimPrefix(cut(f.Landmark, maxPlace)+", "+cut(f.SubCity, maxName), ", "))
}

func (f Facts) reason() string {
	if f.Reason == "" {
		return ""
	}
	return stop("Reason: " + f.Reason)
}

func (f Facts) dispute() string {
	if f.DisputeUntil.IsZero() {
		return ""
	}
	return "You can dispute this until " + f.when(f.DisputeUntil) + "."
}

func stop(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasSuffix(s, ".") || strings.HasSuffix(s, "?") || strings.HasSuffix(s, "…") {
		return s
	}
	return s + "."
}

func sentences(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), " ")
}

func cut(s string, n int) string { return fit(strings.Join(strings.Fields(s), " "), n) }

// fit shortens s to at most n characters.
func fit(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimRight(string([]rune(s)[:n-1]), " ,.") + "…"
}
