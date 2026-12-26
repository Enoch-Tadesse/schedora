package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/domain/notify"
	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// Events that end in a notification without being a booking change.
const (
	EventNewDevice           = "account.new_device"
	EventReminder24h         = "reminder.h24"
	EventReminder2h          = "reminder.h2"
	EventReminderUndelivered = "reminder.undelivered"
)

// ReminderEvents lists the reminder events; the worker registers a handler for
// each.
var ReminderEvents = []string{EventReminder24h, EventReminder2h, EventReminderUndelivered}

// overtaking are the events that say where a booking stands. Once a newer one
// exists, older news about the same booking is not sent any more (AC-032). A
// relocation is not one of them: it says nothing about a request or a deposit.
var overtaking = []string{
	EventBookingCreated, EventBookingApproved, EventBookingDeclined, EventBookingExpired, EventBookingCancelled,
	EventBookingRescheduled, EventBookingCompleted, EventBookingNoShow,
}

var caseEvents = []string{EventBookingFailureReported, EventBookingDisputeResolved, EventBookingReportResolved}

// ReminderEventPayload is a booking event about one reminder.
type ReminderEventPayload struct {
	BookingEventPayload
	ReminderID string `json:"reminder_id"`
}

// Notifier turns outbox events into inbox entries and push deliveries (TSP
// §5.9). It runs in the worker, inside the dispatcher's transaction.
type Notifier struct {
	clock  clock.Clock
	outbox *repository.OutboxWriter
}

// NewNotifier returns a Notifier.
func NewNotifier(c clock.Clock) *Notifier {
	return &Notifier{clock: c, outbox: repository.NewOutboxWriter(c)}
}

// notice is one message for one group of people.
type notice struct {
	typ notify.Type
	to  audience
}

type audience int

const (
	toCustomer audience = iota + 1
	toDesk              // owners and receptionists
	toBusiness          // the desk and the staff member's own login
	toStaff             // the staff member's own login
)

// HandleBooking notifies people about a booking event.
func (n *Notifier) HandleBooking(ctx context.Context, tx pgx.Tx, ev repository.OutboxEvent) error {
	var p ReminderEventPayload
	if err := json.Unmarshal(ev.Payload, &p); err != nil {
		return fmt.Errorf("decode %s: %w", ev.EventType, err)
	}
	q := repository.Queries(tx)
	// Cases stay worth reading whatever happens to the booking afterwards.
	if !slices.Contains(caseEvents, ev.EventType) {
		if old, err := overtaken(ctx, q, p.BookingID, ev.EventType, ev.AggregateVersion); err != nil || old {
			return err
		}
	}
	b, err := loadNotifyBooking(ctx, q, p.BookingID)
	if err != nil {
		return err
	}
	by, err := b.lastActor(ctx, q, ev.EventType)
	if err != nil {
		return err
	}
	notices := b.notices(ev.EventType, by)
	if len(notices) == 0 {
		return nil
	}
	now := n.clock.Now()
	facts := b.facts(by, now)
	told := map[string]bool{by.userID: by.isBusiness()} // nobody is told what they just did
	for _, no := range notices {
		people, err := b.people(ctx, q, no.to)
		if err != nil {
			return err
		}
		for _, userID := range people {
			if told[userID] {
				continue
			}
			told[userID] = true
			sent, err := n.deliver(ctx, tx, ev.ID, userID, p.BookingID, notify.Render(no.typ, facts), b.loc, b.start, now)
			if err != nil {
				return err
			}
			if no.typ.IsReminder() {
				if err := n.trackReminder(ctx, tx, p, b.Version, sent); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// HandleApplicationDecided tells the owners of a business whether it may take
// bookings.
func (n *Notifier) HandleApplicationDecided(ctx context.Context, tx pgx.Tx, ev repository.OutboxEvent) error {
	var p ApplicationDecidedPayload
	if err := json.Unmarshal(ev.Payload, &p); err != nil {
		return fmt.Errorf("decode %s: %w", ev.EventType, err)
	}
	q := repository.Queries(tx)
	app, err := q.GetApplication(ctx, p.ApplicationID)
	if err != nil {
		return fmt.Errorf("load application %s: %w", p.ApplicationID, err)
	}
	business, err := loadProvider(ctx, q, p.ProviderID)
	if err != nil {
		return fmt.Errorf("load provider %s: %w", p.ProviderID, err)
	}
	owners, err := q.ListProviderOwners(ctx, p.ProviderID)
	if err != nil {
		return fmt.Errorf("list owners of %s: %w", p.ProviderID, err)
	}
	typ := notify.ApplicationApproved
	if app.Status == ApplicationRejected {
		typ = notify.ApplicationRejected
	}
	loc, err := loadZone(business.TimeZone)
	if err != nil {
		return err
	}
	now := n.clock.Now()
	m := notify.Render(typ, notify.Facts{ProviderID: p.ProviderID, Provider: business.Name, Missing: app.MissingItems, Reason: app.Reason.String})
	for _, owner := range owners {
		if _, err := n.deliver(ctx, tx, ev.ID, owner, "", m, loc, now, now); err != nil {
			return err
		}
	}
	return nil
}

// HandleNewDevice tells a person about a sign-in from an unknown device.
func (n *Notifier) HandleNewDevice(ctx context.Context, tx pgx.Tx, ev repository.OutboxEvent) error {
	var p struct {
		UserID      string `json:"user_id"`
		DeviceLabel string `json:"device_label"`
	}
	if err := json.Unmarshal(ev.Payload, &p); err != nil {
		return fmt.Errorf("decode %s: %w", ev.EventType, err)
	}
	now := n.clock.Now()
	_, err := n.deliver(ctx, tx, ev.ID, p.UserID, "", notify.Render(notify.NewSignIn, notify.Facts{Device: p.DeviceLabel}), time.UTC, now, now)
	return err
}

func overtaken(ctx context.Context, q *sqlcgen.Queries, bookingID, event string, version *int32) (bool, error) {
	if version == nil {
		return false, nil
	}
	by := overtaking
	if event == EventBookingRelocated { // the latest place is the one to know
		by = append(slices.Clone(overtaking), event)
	}
	old, err := q.HasNewerEvent(ctx, sqlcgen.HasNewerEventParams{BookingID: bookingID, Version: *version, EventTypes: by})
	if err != nil {
		return false, fmt.Errorf("look for newer events of %s: %w", bookingID, err)
	}
	return old, nil
}

// notifyBooking is a booking as messages describe it.
type notifyBooking struct {
	sqlcgen.GetNotifyBookingRow
	snap  booking.Snapshot
	op    booking.Operational
	loc   *time.Location
	start time.Time
}

func loadNotifyBooking(ctx context.Context, q *sqlcgen.Queries, bookingID string) (notifyBooking, error) {
	row, err := q.GetNotifyBooking(ctx, bookingID)
	if err != nil {
		return notifyBooking{}, fmt.Errorf("load booking %s: %w", bookingID, err)
	}
	b := notifyBooking{GetNotifyBookingRow: row, start: row.StartAt.Time}
	if err := json.Unmarshal(row.Snapshot, &b.snap); err != nil {
		return b, fmt.Errorf("decode snapshot of %s: %w", bookingID, err)
	}
	if err := json.Unmarshal(row.Operational, &b.op); err != nil {
		return b, fmt.Errorf("decode operational of %s: %w", bookingID, err)
	}
	b.loc, err = loadZone(row.TimeZone)
	return b, err
}

// actedBy is who caused an event, and the reason they gave.
type actedBy struct {
	userID string
	role   booking.Actor
	reason string
}

func (a actedBy) isBusiness() bool {
	return a.role == booking.ActorOwner || a.role == booking.ActorReceptionist || a.role == booking.ActorStaff
}

func (a actedBy) isCustomer() bool {
	return a.role == booking.ActorCustomer || a.role == booking.ActorManageLink
}

// historyActions are the history entries that events were written with.
var historyActions = map[string]string{
	EventBookingCreated: "created", EventBookingApproved: "approved", EventBookingDeclined: "declined",
	EventBookingCancelled: "cancelled", EventBookingRescheduled: "rescheduled", EventBookingNoShow: "no_show",
	EventBookingShortened: "shortened", EventBookingRelocated: "relocated",
}

func (b *notifyBooking) lastActor(ctx context.Context, q *sqlcgen.Queries, event string) (actedBy, error) {
	action, ok := historyActions[event]
	if !ok {
		return actedBy{role: booking.ActorSystem}, nil
	}
	row, err := q.LastBookingAction(ctx, sqlcgen.LastBookingActionParams{BookingID: b.ID, Actions: []string{action}})
	if err != nil {
		return actedBy{}, fmt.Errorf("find who %s %s: %w", action, b.ID, err)
	}
	return actedBy{userID: row.ActorUserID.String, role: booking.Actor(row.ActorRole), reason: row.Reason.String}, nil
}

// notices decides who hears what about an event (UFS §7). Events that mean
// nothing to anybody's inbox give none.
func (b *notifyBooking) notices(event string, by actedBy) []notice {
	status := booking.Status(b.Status)
	switch event {
	case EventBookingCreated:
		switch {
		case status == booking.Confirmed:
			return []notice{{notify.BookingConfirmed, toCustomer}, {notify.NewBooking, toBusiness}}
		case booking.AwaitingApproval(status, b.snap.ApprovalRequired, b.Approved, b.PaymentStatus):
			return []notice{{notify.ApprovalRequest, toDesk}}
		}
	case EventBookingApproved:
		if status == booking.Confirmed {
			// The desk answered the request; the staff member hears of it now.
			return []notice{{notify.BookingConfirmed, toCustomer}, {notify.NewBooking, toStaff}}
		}
		return []notice{{notify.DepositDue, toCustomer}}
	case EventBookingDeclined:
		return []notice{{notify.RequestDeclined, toCustomer}}
	case EventBookingExpired:
		if b.Approved || !b.snap.ApprovalRequired {
			return []notice{{notify.DepositExpired, toCustomer}}
		}
		return []notice{{notify.RequestExpired, toCustomer}}
	case EventBookingRescheduled:
		if by.isCustomer() {
			return []notice{{notify.BookingMoved, toCustomer}, {notify.CustomerMoved, toBusiness}}
		}
		return []notice{{notify.BookingChanged, toCustomer}}
	case EventBookingRelocated:
		return []notice{{notify.BookingChanged, toCustomer}}
	case EventBookingShortened:
		return []notice{{notify.BookingShortened, toCustomer}}
	case EventBookingCancelled:
		if !by.isCustomer() {
			return []notice{{notify.BookingCancelled, toCustomer}}
		}
		out := []notice{{notify.CustomerCancelled, toBusiness}}
		if b.PenaltyAppliedAt.Valid {
			out = append(out, notice{notify.LateCancelPenalty, toCustomer})
		}
		return out
	case EventBookingNoShow:
		return []notice{{notify.MarkedMissed, toCustomer}}
	case EventBookingFailureReported:
		return []notice{{notify.ProblemReported, toDesk}}
	case EventBookingDisputeResolved:
		return []notice{{notify.DisputeDecided, toCustomer}}
	case EventBookingReportResolved:
		return []notice{{notify.ReportDecided, toCustomer}}
	case EventReminder24h:
		return []notice{{notify.Reminder24h, toCustomer}}
	case EventReminder2h:
		return []notice{{notify.Reminder2h, toCustomer}}
	case EventReminderUndelivered:
		return []notice{{notify.ReminderUndelivered, toDesk}}
	}
	return nil
}

func (b *notifyBooking) facts(by actedBy, now time.Time) notify.Facts {
	f := notify.Facts{
		BookingID: b.ID, ProviderID: b.ProviderID, Sensitive: b.snap.Sensitive,
		Service: b.snap.ServiceName, Staff: b.op.StaffName, Provider: b.op.ProviderName, Customer: b.AttendeeName,
		Landmark: b.op.Landmark, SubCity: b.op.SubCity, Notes: b.op.ArrivalNotes, Reason: by.reason,
		Start: b.start, End: b.EndAt.Time, Zone: b.loc, AnswerBy: b.ExpiresAt.Time, Now: now,
	}
	if b.PenaltyAppliedAt.Valid {
		f.DisputeUntil = booking.DisputeUntil(b.PenaltyAppliedAt.Time)
	}
	return f
}

func (b *notifyBooking) people(ctx context.Context, q *sqlcgen.Queries, to audience) ([]string, error) {
	if to == toCustomer {
		if !b.BookingAccountID.Valid {
			return nil, nil
		}
		return []string{b.BookingAccountID.String}, nil
	}
	members, err := q.ListNotifyMembers(ctx, sqlcgen.ListNotifyMembersParams{ProviderID: b.ProviderID, StaffID: b.StaffID})
	if err != nil {
		return nil, fmt.Errorf("list members of %s: %w", b.ProviderID, err)
	}
	var out []string
	for _, m := range members {
		staff := m.Role == provider.RoleStaff
		if to == toBusiness || staff == (to == toStaff) {
			out = append(out, m.UserID)
		}
	}
	return out, nil
}

// delivered is what became of one message.
type delivered struct {
	notificationID string // empty when the event was handled before
	reachable      bool
}

// deliver writes one inbox entry and a delivery for each device of the
// recipient. Pushes that are not urgent wait for the end of quiet hours,
// unless the appointment starts before that.
func (n *Notifier) deliver(ctx context.Context, tx pgx.Tx, eventID, userID, bookingID string, m notify.Message, loc *time.Location, start, now time.Time) (delivered, error) {
	q := repository.Queries(tx)
	out := delivered{notificationID: id.New(id.Notification)}
	added, err := q.InsertNotification(ctx, sqlcgen.InsertNotificationParams{
		ID: out.notificationID, RecipientUserID: userID, EventID: eventID, BookingID: repository.OptionalText(bookingID),
		Type: string(m.Type), Title: m.Title, Body: m.Body, DeepLink: m.DeepLink, Urgent: m.Urgent, Now: repository.Timestamptz(now),
	})
	if err != nil {
		return delivered{}, fmt.Errorf("insert notification: %w", err)
	}
	if added == 0 {
		return delivered{}, nil
	}
	devices, err := q.ListLiveSubscriptions(ctx, userID)
	if err != nil {
		return delivered{}, fmt.Errorf("list devices: %w", err)
	}
	if len(devices) == 0 {
		return out, q.SetNoSubscription(ctx, sqlcgen.SetNoSubscriptionParams{ID: out.notificationID, Now: repository.Timestamptz(now)})
	}
	out.reachable = true
	sendAt := now
	if !m.Urgent {
		if sendAt, err = holdPush(ctx, tx, loc, start, now); err != nil {
			return delivered{}, err
		}
	}
	for _, device := range devices {
		if err := q.InsertPushDelivery(ctx, sqlcgen.InsertPushDeliveryParams{
			ID: id.New(id.PushDelivery), NotificationID: out.notificationID, SubscriptionID: device,
			NextAttemptAt: repository.Timestamptz(sendAt), Now: repository.Timestamptz(now),
		}); err != nil {
			return delivered{}, fmt.Errorf("insert push delivery: %w", err)
		}
	}
	return out, nil
}

// holdPush moves the sending time of a push that is not urgent to the end of
// quiet hours, unless the appointment starts before that.
func holdPush(ctx context.Context, tx pgx.Tx, loc *time.Location, start, at time.Time) (time.Time, error) {
	quiet, err := quietHours(ctx, tx)
	if err != nil {
		return at, err
	}
	if held := quiet.HoldUntil(at, loc); held.Before(start) || !start.After(at) {
		return held, nil
	}
	return at, nil
}

func quietHours(ctx context.Context, tx pgx.Tx) (booking.QuietHours, error) {
	ps, err := repository.LoadSettings(ctx, tx)
	if err != nil {
		return booking.QuietHours{}, err
	}
	return booking.ParseQuietHours(ps.QuietHoursStart, ps.QuietHoursEnd)
}

// trackReminder links a reminder to its message. A customer without a device
// cannot have seen it, so the business hears about it at once.
func (n *Notifier) trackReminder(ctx context.Context, tx pgx.Tx, p ReminderEventPayload, version int32, d delivered) error {
	if d.notificationID == "" {
		return nil
	}
	q := repository.Queries(tx)
	if err := q.SetReminderNotification(ctx, sqlcgen.SetReminderNotificationParams{ID: p.ReminderID, NotificationID: pgText(d.notificationID)}); err != nil {
		return fmt.Errorf("link reminder: %w", err)
	}
	if d.reachable {
		return nil
	}
	return undelivered(ctx, tx, n.outbox, p, version)
}

func undelivered(ctx context.Context, tx pgx.Tx, w *repository.OutboxWriter, p ReminderEventPayload, version int32) error {
	if err := repository.Queries(tx).SetReminderStatus(ctx, sqlcgen.SetReminderStatusParams{ID: p.ReminderID, Status: "undelivered"}); err != nil {
		return fmt.Errorf("mark reminder undelivered: %w", err)
	}
	return emitReminder(ctx, tx, w, EventReminderUndelivered, p, version)
}

func emitReminder(ctx context.Context, tx pgx.Tx, w *repository.OutboxWriter, event string, p ReminderEventPayload, version int32) error {
	if !slices.Contains(ReminderEvents, event) {
		return fmt.Errorf("unknown reminder event %q", event)
	}
	_, err := w.Write(ctx, tx, "booking", p.BookingID, &version, event, p)
	return err
}

// QueueDueReminders is one batch of the reminder sender (S12-T06): it rechecks
// every due reminder against its booking and writes an event for those that
// still apply. It returns how many it looked at.
func QueueDueReminders(ctx context.Context, tx pgx.Tx, w *repository.OutboxWriter, limit int32, now time.Time) (int, error) {
	q := repository.Queries(tx)
	rows, err := q.ClaimDueReminders(ctx, sqlcgen.ClaimDueRemindersParams{Now: repository.Timestamptz(now), RowLimit: limit})
	if err != nil {
		return 0, fmt.Errorf("claim due reminders: %w", err)
	}
	for _, r := range rows {
		state := booking.DueReminder{
			Kind: booking.ReminderKind(r.Kind), PlannedFor: r.AppointmentStart.Time,
			Status: booking.Status(r.Status), Start: r.StartAt.Time, HasAccount: r.HasAccount,
		}.Decide(now)
		var queuedAt pgtype.Timestamptz
		if state == booking.ReminderQueued {
			queuedAt = repository.Timestamptz(now)
		}
		if err := q.SetReminderStatus(ctx, sqlcgen.SetReminderStatusParams{ID: r.ID, Status: state, QueuedAt: queuedAt}); err != nil {
			return 0, fmt.Errorf("update reminder %s: %w", r.ID, err)
		}
		if state != booking.ReminderQueued {
			continue
		}
		event := EventReminder24h
		if booking.ReminderKind(r.Kind) == booking.Reminder2h {
			event = EventReminder2h
		}
		if err := emitReminder(ctx, tx, w, event, ReminderEventPayload{
			BookingEventPayload: BookingEventPayload{BookingID: r.BookingID, ProviderID: r.ProviderID, Status: r.Status}, ReminderID: r.ID,
		}, r.Version); err != nil {
			return 0, err
		}
	}
	return len(rows), nil
}

// FlagUnconfirmedReminders is one batch of the receipt checker (S12-T07):
// reminders that no device has shown within 30 minutes count as undelivered,
// and the business is told while the appointment is still to come.
func FlagUnconfirmedReminders(ctx context.Context, tx pgx.Tx, w *repository.OutboxWriter, limit int32, now time.Time) (int, error) {
	q := repository.Queries(tx)
	rows, err := q.ClaimUnconfirmedReminders(ctx, sqlcgen.ClaimUnconfirmedRemindersParams{
		Cutoff: repository.Timestamptz(now.Add(-notify.ReceiptWindow)), RowLimit: limit,
	})
	if err != nil {
		return 0, fmt.Errorf("claim unconfirmed reminders: %w", err)
	}
	for _, r := range rows {
		// Nobody needs a call about a booking that has ended, has begun or has
		// moved to another time.
		quiet := ""
		switch {
		case !r.StartAt.Time.Equal(r.AppointmentStart.Time):
			quiet = "cancelled"
		case booking.Status(r.Status) != booking.Confirmed || !r.StartAt.Time.After(now):
			quiet = "undelivered"
		}
		if quiet != "" {
			if err := q.SetReminderStatus(ctx, sqlcgen.SetReminderStatusParams{ID: r.ID, Status: quiet}); err != nil {
				return 0, fmt.Errorf("mark reminder %s: %w", quiet, err)
			}
			continue
		}
		if err := undelivered(ctx, tx, w, ReminderEventPayload{
			BookingEventPayload: BookingEventPayload{BookingID: r.BookingID, ProviderID: r.ProviderID, Status: r.Status}, ReminderID: r.ID,
		}, r.Version); err != nil {
			return 0, err
		}
	}
	return len(rows), nil
}
