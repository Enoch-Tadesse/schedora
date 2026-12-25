package booking

import (
	"slices"
	"time"
)

// Actor is who changes a booking.
type Actor string

// Actors.
const (
	ActorCustomer     Actor = "customer"
	ActorOwner        Actor = "owner"
	ActorReceptionist Actor = "receptionist"
	ActorStaff        Actor = "staff"
	ActorAdmin        Actor = "admin"
	ActorSystem       Actor = "system"
	// ActorManageLink is whoever holds a manage link. History records it; the
	// rules are the customer's.
	ActorManageLink Actor = "manage_link"
)

type move struct{ from, to Status }

var (
	desk     = []Actor{ActorOwner, ActorReceptionist}
	business = []Actor{ActorOwner, ActorReceptionist, ActorStaff}
)

// moves is the transition table of TSP §5.5. confirmed to confirmed covers
// arrival, shortening and rescheduling, whose rules differ by action.
var moves = map[move][]Actor{
	{Pending, Confirmed}:        desk,
	{Pending, Declined}:         desk,
	{Pending, Expired}:          {ActorSystem},
	{Pending, Cancelled}:        {ActorCustomer},
	{Confirmed, Confirmed}:      append([]Actor{ActorCustomer}, business...),
	{Confirmed, Completed}:      append([]Actor{ActorSystem, ActorAdmin}, business...),
	{Confirmed, NoShow}:         business,
	{Confirmed, ProviderNoShow}: {ActorAdmin},
	{Confirmed, Cancelled}:      append([]Actor{ActorCustomer, ActorAdmin}, desk...),
	{NoShow, Completed}:         {ActorAdmin},
	{NoShow, ProviderNoShow}:    {ActorAdmin},
	{Completed, ProviderNoShow}: {ActorAdmin},
}

// CanMove reports whether actor may take a booking from one status to another.
// Pass the effective status: an overdue pending booking is already expired.
func CanMove(from, to Status, actor Actor) bool {
	return slices.Contains(moves[move{from, to}], actor)
}

// Windows around an appointment (TSP §5.5).
const (
	arrivalLead       = 60 * time.Minute
	noShowTail        = 24 * time.Hour
	autoCompleteAfter = 48 * time.Hour
)

// Times are the instants a booking's windows are measured from.
type Times struct {
	Start, End time.Time
	Grace      time.Duration
}

func within(now, from, until time.Time) bool { return !now.Before(from) && now.Before(until) }

// ArrivalOpen is from 60 minutes before the start until the end.
func (t Times) ArrivalOpen(now time.Time) bool { return within(now, t.Start.Add(-arrivalLead), t.End) }

// LateOutcomeOpen is from the start plus grace until the end.
func (t Times) LateOutcomeOpen(now time.Time) bool { return within(now, t.Start.Add(t.Grace), t.End) }

// NoShowOpen is from the start plus grace until 24 hours after the end.
func (t Times) NoShowOpen(now time.Time) bool {
	return within(now, t.Start.Add(t.Grace), t.End.Add(noShowTail))
}

// CompleteOpen is from the start until auto-completion.
func (t Times) CompleteOpen(now time.Time) bool {
	return within(now, t.Start, t.End.Add(autoCompleteAfter))
}

// CancelOpen is until the end for the customer and until the start for the
// business, which afterwards records an outcome instead.
func (t Times) CancelOpen(actor Actor, now time.Time) bool {
	if actor == ActorCustomer {
		return now.Before(t.End)
	}
	return now.Before(t.Start)
}

// AwaitingApproval reports whether a pending booking still needs the
// business's answer, rather than only a deposit.
func AwaitingApproval(s Status, approvalRequired, approved bool, paymentStatus string) bool {
	return s == Pending && !approved && (approvalRequired || paymentStatus != PaymentAwaiting)
}
