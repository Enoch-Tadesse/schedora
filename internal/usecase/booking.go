package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/schedora/schedora/internal/domain/availability"
	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/cursor"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// Booking outbox events. Notifications (S12) render them.
const (
	EventBookingCreated     = "booking.created"
	EventBookingApproved    = "booking.approved"
	EventBookingDeclined    = "booking.declined"
	EventBookingExpired     = "booking.expired"
	EventBookingCancelled   = "booking.cancelled"
	EventBookingRescheduled = "booking.rescheduled"
	EventBookingArrived     = "booking.arrived"
	EventBookingShortened   = "booking.shortened"
	EventBookingCompleted   = "booking.completed"
	// EventBookingNoShow also starts the customer's 48 hours to dispute.
	EventBookingNoShow          = "booking.no_show"
	EventBookingDisputed        = "booking.disputed"
	EventBookingFailureReported = "booking.failure_reported"
	EventBookingPenaltySettled  = "booking.penalty_settled"
	EventBookingRelocated       = "booking.relocated" // the business has moved
	EventBookingDisputeResolved = "booking.dispute_resolved"
	EventBookingReportResolved  = "booking.report_resolved"
)

// BookingEvents lists every booking event: only these can be emitted, and the
// worker registers a handler for each.
var BookingEvents = []string{
	EventBookingCreated, EventBookingApproved, EventBookingDeclined,
	EventBookingExpired, EventBookingCancelled, EventBookingRescheduled,
	EventBookingArrived, EventBookingShortened, EventBookingCompleted, EventBookingNoShow,
	EventBookingDisputed, EventBookingFailureReported, EventBookingPenaltySettled, EventBookingRelocated,
	EventBookingDisputeResolved, EventBookingReportResolved,
}

// BookingEventPayload names the booking; consumers read its current state.
type BookingEventPayload struct {
	BookingID  string `json:"booking_id"`
	ProviderID string `json:"provider_id"`
	Status     string `json:"status"`
}

// BookingDeps holds the dependencies of BookingService.
type BookingDeps struct {
	DB       *repository.DB
	Clock    clock.Clock
	Logger   *slog.Logger
	Settings SettingsGetter
	Cursors  *cursor.Signer
	Outbox   *repository.OutboxWriter
	Audit    *repository.AuditWriter
	// APIBaseURL builds staff calendar feed links.
	APIBaseURL string
	// WebBaseURL builds manage links.
	WebBaseURL string
	// VerifiedPhoneAvailable is the decision-30 feature flag: while it is off,
	// VERIFIED_PHONE_REQUIRED is never raised.
	VerifiedPhoneAvailable bool
}

// BookingService quotes, creates and reads bookings (TSP §4.5, §4.6, §5.4).
type BookingService struct {
	d BookingDeps
}

// NewBookingService constructs a BookingService.
func NewBookingService(d BookingDeps) *BookingService {
	if d.Logger == nil {
		d.Logger = slog.New(slog.DiscardHandler)
	}
	if d.Outbox == nil {
		d.Outbox = repository.NewOutboxWriter(d.Clock)
	}
	if d.Audit == nil {
		d.Audit = repository.NewAuditWriter(d.Clock)
	}
	return &BookingService{d: d}
}

// BookingRequest is what a customer asks for.
type BookingRequest struct {
	ProviderID string
	ServiceID  string
	// AddedServiceIDs are done in the same visit by the same staff member.
	AddedServiceIDs []string
	OptionIDs       []string
	StaffID         string // empty: any available staff
	Start           time.Time
	AttendeeID      string
}

// AcceptedTerms are the quote values the customer saw and confirmed.
type AcceptedTerms struct {
	PolicyVersionID string
	TotalMinor      int64
}

// BookingLimits are the platform settings a booking request needs. Read them
// before opening the transaction: the settings reader uses its own connection.
type BookingLimits struct {
	MaxPending             int
	MaxPerDay              int
	StrikeDepositThreshold int
	Quiet                  booking.QuietHours
}

// Limits returns the current booking limits.
func (s *BookingService) Limits(ctx context.Context) (BookingLimits, error) {
	ps, err := s.d.Settings.Get(ctx)
	if err != nil {
		return BookingLimits{}, err
	}
	quiet, err := booking.ParseQuietHours(ps.QuietHoursStart, ps.QuietHoursEnd)
	if err != nil {
		return BookingLimits{}, err
	}
	return BookingLimits{
		MaxPending:             ps.MaxPendingPerCustomer,
		MaxPerDay:              ps.MaxBookingsPerDay,
		StrikeDepositThreshold: ps.StrikeDepositThreshold,
		Quiet:                  quiet,
	}, nil
}

// bookingPlan is a request checked against everything except the calendar.
type bookingPlan struct {
	prov        sqlcgen.GetBookingProviderRow
	loc         *time.Location
	svc         sqlcgen.GetBookingServiceRow // all chosen services as one
	serviceIDs  []string
	options     []booking.SnapshotOption
	policyID    string
	policy      provider.Policy
	price       booking.Price
	terms       booking.Terms
	attendee    sqlcgen.GetBookableAttendeeRow
	by          creator
	duration    int // services plus options, minutes
	appointment availability.Range
	blocked     availability.Range
	window      availability.Window
	now         time.Time
	candidates  []string
}

// creator is who makes a booking and on what terms.
type creator struct {
	role      booking.Actor
	accountID string // the customer account that sees it; empty for walk-ins
	// desk marks a booking made at the front desk (TSP §4.17): always confirmed,
	// no deposit, no minimum notice, no customer caps. Its transaction already
	// runs in the provider scope.
	desk bool
	// overrideReason lets the desk book outside working hours. It applies only
	// once allowOverride is set, after every working calendar was tried.
	overrideReason string
	allowOverride  bool
	overridden     bool
}

// inCalendar runs fn with the business's calendar in reach.
func (p *bookingPlan) inCalendar(ctx context.Context, tx pgx.Tx, userID, providerID string, fn func() error) error {
	if p.by.desk {
		return fn()
	}
	return repository.InProviderScope(ctx, tx, userID, providerID, fn)
}

func (r *BookingRequest) normalize() error {
	if r.ProviderID == "" || r.ServiceID == "" {
		return errs.New(errs.NotFound)
	}
	p := provider.NewProblems()
	if r.AttendeeID == "" {
		p.Add("attendee_id", "is required")
	}
	if r.Start.IsZero() || !r.Start.Equal(r.Start.Truncate(time.Minute)) {
		p.Add("start", "must be a time on a whole minute")
	}
	r.AddedServiceIDs = visitServices(r.ServiceID, r.AddedServiceIDs)[1:]
	if err := checkServiceCount(append([]string{r.ServiceID}, r.AddedServiceIDs...)); err != nil {
		return err
	}
	r.OptionIDs = sortedUnique(r.OptionIDs)
	if len(r.OptionIDs) > maxOptionIDs {
		p.Add("option_ids", fmt.Sprintf("must list at most %d options", maxOptionIDs))
	}
	if !p.Empty() {
		return invalid(p)
	}
	r.Start = r.Start.UTC()
	return nil
}

// plan runs steps 3 and 4 of TSP §5.4 in the customer scope: the provider,
// service, policy and price, then the customer's own limits, then notice and
// advance. accepted is nil for a quote.
func (s *BookingService) plan(ctx context.Context, tx pgx.Tx, customerID string, r BookingRequest, accepted *AcceptedTerms, lim BookingLimits) (bookingPlan, error) {
	q := repository.Queries(tx)
	p := bookingPlan{now: s.d.Clock.Now(), by: creator{role: booking.ActorCustomer, accountID: customerID}}
	if err := p.loadOffer(ctx, tx, customerID, r); err != nil {
		return p, err
	}
	var err error
	if p.attendee, err = q.GetBookableAttendee(ctx, sqlcgen.GetBookableAttendeeParams{ID: r.AttendeeID, UserID: customerID}); err != nil {
		return p, notFoundOr(err)
	}
	p.terms = booking.Terms{
		ApprovalMode:    p.prov.BookingMode == provider.BookingModeApproval,
		DepositRequired: p.price.DepositMinor > 0,
		ResponseWindow:  minutesDuration(p.prov.ResponseWindowMinutes),
		DepositWindow:   minutesDuration(p.prov.DepositWindowMinutes),
	}
	if accepted != nil {
		if accepted.PolicyVersionID != p.policyID {
			return p, errs.New(errs.PolicyChanged)
		}
		if accepted.TotalMinor != p.price.TotalMinor {
			return p, errs.New(errs.PriceChanged)
		}
	}
	if err := s.checkCustomer(ctx, q, customerID, p, lim); err != nil {
		return p, err
	}

	p.window = availability.Window{
		Now:            p.now,
		MinNotice:      minutesDuration(p.prov.MinNoticeMinutes),
		MaxAdvance:     time.Duration(p.prov.MaxAdvanceDays) * 24 * time.Hour,
		Hold:           p.terms.Hold(),
		ApprovalCutoff: minutesDuration(p.prov.ApprovalCutoffMinutes),
	}
	switch p.window.Check(r.Start) {
	case availability.NoticeTooShort, availability.PastApprovalCutoff:
		return p, errs.New(errs.NoticeTooShort)
	case availability.BeyondMaxAdvance:
		return p, errs.New(errs.BeyondMaxAdvance)
	}
	return p, nil
}

// loadOffer reads what is on offer, whoever books it: the provider, service,
// options, staff, policy and price.
func (p *bookingPlan) loadOffer(ctx context.Context, tx pgx.Tx, userID string, r BookingRequest) error {
	q := repository.Queries(tx)
	var err error
	if p.prov, err = q.GetBookingProvider(ctx, r.ProviderID); err != nil {
		return notFoundOr(err)
	}
	switch {
	case p.prov.Status == "verified":
	case p.prov.Status == "suspended", p.by.desk:
		return errs.New(errs.ProviderNotBookable)
	default:
		// Visible to its own members only; nobody books it yet.
		return errs.New(errs.NotFound)
	}
	if p.loc, err = loadZone(p.prov.TimeZone); err != nil {
		return err
	}
	p.serviceIDs = visitServices(r.ServiceID, r.AddedServiceIDs)
	rows := make([]sqlcgen.GetBookingServiceRow, len(p.serviceIDs))
	for i, sid := range p.serviceIDs {
		if rows[i], err = q.GetBookingService(ctx, sqlcgen.GetBookingServiceParams{ID: sid, ProviderID: r.ProviderID}); err != nil {
			return notFoundOr(err)
		}
	}
	if p.svc, err = combineServices(rows, p.prov.DefaultPolicyVersionID); err != nil {
		return err
	}
	if err := p.loadOptions(ctx, q, r); err != nil {
		return err
	}
	p.setTimes(r.Start)
	if err := p.loadCandidates(ctx, tx, userID, r); err != nil {
		return err
	}
	p.price = booking.ComputePrice(p.svc.PriceMinor, optionPrices(p.options), p.policy)
	return nil
}

func (p *bookingPlan) loadOptions(ctx context.Context, q *sqlcgen.Queries, r BookingRequest) error {
	p.options = []booking.SnapshotOption{}
	p.duration = int(p.svc.DurationMinutes)
	if len(r.OptionIDs) == 0 {
		return nil
	}
	rows, err := q.ListBookingOptions(ctx, sqlcgen.ListBookingOptionsParams{ProviderID: r.ProviderID, ServiceIds: p.serviceIDs})
	if err != nil {
		return err
	}
	for _, o := range rows {
		if !slices.Contains(r.OptionIDs, o.ID) {
			continue
		}
		p.options = append(p.options, booking.SnapshotOption{
			ID: o.ID, Name: o.Name, ExtraMinutes: int(o.ExtraMinutes), ExtraPriceMinor: o.ExtraPriceMinor,
		})
		p.duration += int(o.ExtraMinutes)
	}
	if len(p.options) != len(r.OptionIDs) {
		return fieldError("option_ids", "must be options of this service")
	}
	return nil
}

func (p *bookingPlan) setTimes(start time.Time) {
	svc := availability.Service{
		DurationMinutes:     p.duration,
		BufferBeforeMinutes: int(p.svc.BufferBeforeMinutes),
		BufferAfterMinutes:  int(p.svc.BufferAfterMinutes),
	}
	p.appointment = svc.Appointment(start)
	p.blocked = svc.StaffBlocked(start)
}

// localDay returns the provider-local day of the appointment as UTC instants.
func (p *bookingPlan) localDay() (start, end time.Time) {
	d := availability.DateOf(p.appointment.Start.In(p.loc))
	return localMidnight(d, p.loc), localMidnight(d.AddDays(1), p.loc)
}

// loadCandidates ranks the eligible staff, resolves the effective policy and
// checks that the service is bookable at all.
func (p *bookingPlan) loadCandidates(ctx context.Context, tx pgx.Tx, customerID string, r BookingRequest) error {
	q := repository.Queries(tx)
	policyID := p.prov.DefaultPolicyVersionID
	if p.svc.PolicyVersionID.Valid {
		policyID = p.svc.PolicyVersionID
	}
	var effective *provider.Policy
	if policyID.Valid {
		row, err := q.GetBookingPolicy(ctx, sqlcgen.GetBookingPolicyParams{ID: policyID.String, ProviderID: r.ProviderID})
		if err != nil {
			return err
		}
		p.policyID = row.ID
		p.policy = provider.Policy{
			CancellationCutoffHours: int(row.CancellationCutoffHours),
			LateCancelConsequence:   row.LateCancelConsequence,
			RescheduleLimit:         int(row.RescheduleLimit),
			DepositType:             row.DepositType,
			DepositValue:            row.DepositValue,
		}
		effective = &p.policy
	}
	dayStart, dayEnd := p.localDay()
	var ranked []string
	// The ranking counts every booking of the day; the customer scope would
	// only see the customer's own.
	err := p.inCalendar(ctx, tx, customerID, r.ProviderID, func() (err error) {
		ranked, err = q.RankEligibleStaff(ctx, sqlcgen.RankEligibleStaffParams{
			ProviderID: r.ProviderID, ServiceIds: p.serviceIDs, Now: repository.Timestamptz(p.now),
			DayStart: repository.Timestamptz(dayStart), DayEnd: repository.Timestamptz(dayEnd),
		})
		return err
	})
	if err != nil {
		return err
	}
	if reasons := provider.Bookability(provider.ServiceFacts{
		EligibleStaffCount:  len(ranked),
		EffectivePolicy:     effective,
		PaymentInstructions: p.prov.PaymentInstructions.Valid || p.by.desk, // the desk asks for no deposit
	}); len(reasons) > 0 {
		return errs.New(errs.ServiceNotBookable)
	}
	p.candidates = ranked
	if r.StaffID == "" {
		return nil
	}
	if _, err := q.GetStaffInProvider(ctx, sqlcgen.GetStaffInProviderParams{ID: r.StaffID, ProviderID: r.ProviderID}); err != nil {
		return notFoundOr(err)
	}
	if !slices.Contains(ranked, r.StaffID) {
		return errs.New(errs.StaffNotEligible)
	}
	p.candidates = []string{r.StaffID}
	return nil
}

// checkCustomer applies step 4 of TSP §5.4.
func (s *BookingService) checkCustomer(ctx context.Context, q *sqlcgen.Queries, customerID string, p bookingPlan, lim BookingLimits) error {
	now := repository.Timestamptz(p.now)
	standing, err := q.GetCustomerStanding(ctx, sqlcgen.GetCustomerStandingParams{ID: customerID, Now: now})
	if err != nil {
		return err
	}
	if standing.AccountStatus != "active" {
		return errs.New(errs.AccountUnderReview)
	}
	if !p.terms.DepositRequired {
		if standing.ActiveStrikes >= int64(lim.StrikeDepositThreshold) {
			return errs.New(errs.DepositRequired)
		}
		if p.prov.RequireVerifiedPhone && s.d.VerifiedPhoneAvailable && !standing.PhoneVerified {
			return errs.New(errs.VerifiedPhoneRequired)
		}
	}
	dayStart, dayEnd := p.localDay()
	n, err := q.CountCustomerBookings(ctx, sqlcgen.CountCustomerBookingsParams{
		CustomerID: customerID, ProviderID: p.prov.ID, Now: now,
		DayStart: repository.Timestamptz(dayStart), DayEnd: repository.Timestamptz(dayEnd),
	})
	if err != nil {
		return err
	}
	if n.Pending >= int64(lim.MaxPending) {
		return errs.New(errs.PendingLimitReached).WithDetails(map[string]any{"limit": lim.MaxPending})
	}
	if limit := p.prov.MaxFutureBookingsPerCustomer; n.FutureAtProvider >= int64(limit) {
		return errs.New(errs.BookingCapReached).WithDetails(map[string]any{"cap": "provider", "limit": limit})
	}
	if n.OnDay >= int64(lim.MaxPerDay) {
		return errs.New(errs.BookingCapReached).WithDetails(map[string]any{"cap": "day", "limit": lim.MaxPerDay})
	}
	return nil
}

// workingTimeCovers validates the blocked range against schedules and time off
// read from PostgreSQL. Bookings are not looked at here.
func (p *bookingPlan) workingTimeCovers(ctx context.Context, q *sqlcgen.Queries, staffIDs []string) (map[string]bool, error) {
	first := availability.DateOf(p.blocked.Start.In(p.loc)).AddDays(-1)
	last := availability.DateOf(p.blocked.End.In(p.loc))
	cals, err := loadCalendars(ctx, q, p.prov.ID, p.loc, staffIDs, first, last)
	if err != nil {
		return nil, err
	}
	covered := make(map[string]bool, len(staffIDs))
	for _, sid := range staffIDs {
		covered[sid] = availability.Covers(cals[sid], p.blocked)
	}
	return covered, nil
}

// expiresAt is when a booking made now would lapse, or nil when it is
// confirmed at once.
func (p *bookingPlan) expiresAt() *time.Time {
	if p.terms.Hold() == 0 {
		return nil
	}
	exp, _ := p.window.ExpiresAt(p.appointment.Start)
	return &exp
}

func (p *bookingPlan) snapshot() booking.Snapshot {
	return booking.Snapshot{
		ServiceName:         p.svc.Name,
		Sensitive:           p.svc.Sensitive,
		Currency:            p.svc.Currency,
		PriceMinor:          p.price.ServiceMinor,
		OptionsTotalMinor:   p.price.OptionsMinor,
		TotalMinor:          p.price.TotalMinor,
		DepositMinor:        p.price.DepositMinor,
		DurationMinutes:     p.duration,
		BufferBeforeMinutes: int(p.svc.BufferBeforeMinutes),
		BufferAfterMinutes:  int(p.svc.BufferAfterMinutes),
		Options:             p.options,
		Policy: booking.SnapshotPolicy{
			CancellationCutoffHours: p.policy.CancellationCutoffHours,
			LateCancelConsequence:   p.policy.LateCancelConsequence,
			RescheduleLimit:         p.policy.RescheduleLimit,
			DepositType:             p.policy.DepositType,
			DepositValue:            p.policy.DepositValue,
		},
		ApprovalRequired: p.terms.ApprovalMode,
	}
}

func (p *bookingPlan) operational(staffName string) booking.Operational {
	return booking.Operational{
		StaffName:    staffName,
		ProviderName: p.prov.Name,
		Lat:          p.prov.Lat,
		Lng:          p.prov.Lng,
		Landmark:     p.prov.Landmark,
		SubCity:      p.prov.SubCity,
		Woreda:       p.prov.Woreda.String,
		ArrivalNotes: p.svc.ArrivalNotes.String,
		TimeZone:     p.prov.TimeZone,
	}
}

func optionPrices(opts []booking.SnapshotOption) []int64 {
	out := make([]int64, len(opts))
	for i, o := range opts {
		out[i] = o.ExtraPriceMinor
	}
	return out
}

// notFoundOr hides a missing row behind 404 and passes other errors through.
func notFoundOr(err error) error {
	if isNotFound(err) {
		return errs.New(errs.NotFound)
	}
	return err
}

// historyEntry is one booking_history row.
type historyEntry struct {
	bookingID, providerID string
	actorUserID           string // empty for the system
	actorRole, action     string
	reason                string
	before, after         map[string]any
	requestID             string
}

func writeHistory(ctx context.Context, q *sqlcgen.Queries, e historyEntry, now time.Time) error {
	var before []byte
	if e.before != nil {
		var err error
		if before, err = json.Marshal(e.before); err != nil {
			return fmt.Errorf("encode booking history: %w", err)
		}
	}
	after, err := json.Marshal(e.after)
	if err != nil {
		return fmt.Errorf("encode booking history: %w", err)
	}
	return q.InsertBookingHistory(ctx, sqlcgen.InsertBookingHistoryParams{
		ID: id.New(id.BookingHistory), BookingID: e.bookingID, ProviderID: e.providerID,
		ActorUserID: repository.OptionalText(e.actorUserID), ActorRole: e.actorRole, Action: e.action,
		Reason: repository.OptionalText(e.reason), Before: before, After: after,
		RequestID: repository.OptionalText(e.requestID), Now: repository.Timestamptz(now),
	})
}

// emitBooking records a booking event with the booking's version, so stale
// events can be dropped.
func emitBooking(ctx context.Context, tx pgx.Tx, w *repository.OutboxWriter, event, bookingID, providerID string, status booking.Status, version int32) error {
	if !slices.Contains(BookingEvents, event) {
		return fmt.Errorf("unknown booking event %q", event)
	}
	_, err := w.Write(ctx, tx, "booking", bookingID, &version, event,
		BookingEventPayload{BookingID: bookingID, ProviderID: providerID, Status: string(status)})
	return err
}

func pgText(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
