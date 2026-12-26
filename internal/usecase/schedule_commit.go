package usecase

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/repository"
)

// What happens to an affected booking.
const (
	ResolveReassign   = "reassign"   // same time, another staff member
	ResolveReschedule = "reschedule" // another time
	ResolveCancel     = "cancel"     // a request is declined
)

// Resolution is the TSP §4.13 answer to one affected booking.
type Resolution struct {
	BookingID       string    `json:"booking_id"`
	ExpectedVersion int       `json:"expected_version"`
	Action          string    `json:"action"`
	StaffID         string    `json:"staff_id"`
	Start           time.Time `json:"start"`
	Reason          string    `json:"reason"` // the customer reads it
}

// ScheduleCommit applies changes that were previewed.
type ScheduleCommit struct {
	Changes     []ScheduleChange `json:"changes"`
	PreviewHash string           `json:"preview_hash"`
	Resolutions []Resolution     `json:"resolutions"`
}

// ScheduleApplied is the TSP §4.13 commit response.
type ScheduleApplied struct {
	Applied       bool             `json:"applied"`
	StaffVersions map[string]int64 `json:"staff_versions"`
	Resolved      []BookingView    `json:"resolved"`
}

// ApplyScheduleChanges applies changes and the resolutions of every affected
// booking together, or nothing (S13-T03). It runs inside the idempotency
// transaction, which undoes everything on a refusal.
func (s *BookingService) ApplyScheduleChanges(ctx context.Context, tx pgx.Tx, c Caller, providerID string, r ScheduleCommit, lim BookingLimits) (ScheduleApplied, error) {
	now := s.d.Clock.Now()
	m, err := resolveMember(ctx, tx, c, providerID, DeskOnly, now)
	if errors.Is(err, errMFANeeded) {
		err = errs.New(errs.MFARequired)
	}
	if err != nil {
		return ScheduleApplied{}, err
	}
	var targets []string
	for i, res := range r.Resolutions {
		if err := res.check(fmt.Sprintf("resolutions[%d].", i)); err != nil {
			return ScheduleApplied{}, err
		}
		if res.StaffID != "" {
			targets = append(targets, res.StaffID)
		}
	}
	preview, e, err := s.applyChanges(ctx, tx, c, m, now, r.Changes, targets)
	if err != nil {
		return ScheduleApplied{}, err
	}
	if preview.PreviewHash != r.PreviewHash {
		return ScheduleApplied{}, errs.New(errs.SchedulePreviewStale)
	}
	resolutions, err := matchResolutions(preview.Affected, r.Resolutions)
	if err != nil {
		return ScheduleApplied{}, err
	}
	out := ScheduleApplied{Applied: true}
	if out.Resolved, err = s.resolveAll(ctx, tx, c, m, resolutions, lim); err != nil {
		return ScheduleApplied{}, err
	}
	if err := s.finishChange(ctx, e); err != nil {
		return ScheduleApplied{}, err
	}
	out.StaffVersions = e.versions
	return out, nil
}

func (r *Resolution) check(field string) error {
	switch {
	case r.BookingID == "":
		return fieldError(field+"booking_id", "is required")
	case !slices.Contains([]string{ResolveReassign, ResolveReschedule, ResolveCancel}, r.Action):
		return fieldError(field+"action", "must be reassign, reschedule or cancel")
	case r.Action == ResolveReassign && r.StaffID == "":
		return fieldError(field+"staff_id", "is required")
	case r.Action == ResolveReschedule && r.Start.IsZero():
		return fieldError(field+"start", "is required")
	case r.Action == ResolveCancel && strings.TrimSpace(r.Reason) == "":
		return fieldError(field+"reason", "is required")
	}
	return nil
}

// resolving is a resolution next to the booking it answers.
type resolving struct {
	Resolution
	affected AffectedBooking
}

// matchResolutions pairs every affected booking with its resolution. The
// cancellations come first: they free time that others may move to.
func matchResolutions(affected []AffectedBooking, given []Resolution) ([]resolving, error) {
	byBooking := make(map[string]Resolution, len(given))
	for i, r := range given {
		if _, twice := byBooking[r.BookingID]; twice {
			return nil, fieldError(fmt.Sprintf("resolutions[%d].booking_id", i), "is resolved twice")
		}
		if !slices.ContainsFunc(affected, func(a AffectedBooking) bool { return a.BookingID == r.BookingID }) {
			return nil, fieldError(fmt.Sprintf("resolutions[%d].booking_id", i), "is not affected by this change")
		}
		byBooking[r.BookingID] = r
	}
	var ends, moves []resolving
	missing := []string{}
	for _, a := range affected {
		r, ok := byBooking[a.BookingID]
		switch {
		case !ok:
			missing = append(missing, a.BookingID)
		case r.Action == ResolveCancel:
			ends = append(ends, resolving{r, a})
		default:
			moves = append(moves, resolving{r, a})
		}
	}
	if len(missing) > 0 {
		return nil, errs.New(errs.UnresolvedBookings).WithDetails(map[string]any{"booking_ids": missing})
	}
	return append(ends, moves...), nil
}

// resolveAll applies every resolution. A booking may move to time that another
// one is about to leave, so what found its time taken is tried again after the
// others, as long as each round settles something. A refused move leaves
// nothing behind (see relocate).
func (s *BookingService) resolveAll(ctx context.Context, tx pgx.Tx, c Caller, m Member, todo []resolving, lim BookingLimits) ([]BookingView, error) {
	done := []BookingView{}
	for len(todo) > 0 {
		var again []resolving
		var refusal error
		for _, r := range todo {
			view, err := s.resolve(ctx, tx, c, m, r, lim)
			if e, ok := errs.As(err); ok && (e.Code == errs.SlotUnavailable || e.Code == errs.AttendeeOverlap) {
				again = append(again, r)
				if refusal == nil {
					refusal = aboutBooking(err, r.BookingID)
				}
				continue
			}
			if err != nil {
				return nil, aboutBooking(err, r.BookingID)
			}
			done = append(done, view)
		}
		if len(again) == len(todo) {
			return nil, refusal
		}
		todo = again
	}
	return done, nil
}

func (s *BookingService) resolve(ctx context.Context, tx pgx.Tx, c Caller, m Member, r resolving, lim BookingLimits) (BookingView, error) {
	if r.Action == ResolveCancel {
		if r.affected.Status == string(booking.Pending) {
			return s.Decline(ctx, tx, c, m.ProviderID, r.BookingID, r.ExpectedVersion, r.Reason)
		}
		// Who leaves in the middle of an appointment cannot finish it.
		return s.cancelByDesk(ctx, tx, c, m.ProviderID, r.BookingID, r.ExpectedVersion, r.Reason, true)
	}
	switch {
	case r.affected.Status == string(booking.Pending):
		return BookingView{}, fieldError("resolutions.action", "a request must be approved before it can move")
	case !r.affected.Movable:
		return BookingView{}, errs.New(errs.InvalidTransition)
	}
	stays := r.StaffID == "" || r.StaffID == r.affected.StaffID
	if stays && (r.Action == ResolveReassign || r.affected.Reason == ReasonStaffRemoved || r.affected.Reason == ReasonNotEligible) {
		return BookingView{}, errs.New(errs.StaffNotEligible)
	}
	req := RescheduleRequest{ExpectedVersion: r.ExpectedVersion, Start: r.Start, StaffID: r.StaffID}
	if r.Action == ResolveReassign {
		req.Start = r.affected.Appointment.Start
	}
	var err error
	if req.Reason, err = cleanReason(r.Reason, false); err != nil {
		return BookingView{}, err
	}
	place, err := repository.Queries(tx).GetBookingPlace(ctx, r.BookingID)
	if err != nil {
		return BookingView{}, notFoundOr(err)
	}
	return s.rescheduleAs(ctx, tx, relocation{
		RescheduleRequest: req, place: place, quiet: lim.Quiet, desk: true,
		by:   actorInfo{c.UserID, booking.Actor(m.Role), c.RequestID},
		back: repository.Scope{Kind: repository.ScopeProvider, UserID: c.UserID, ProviderID: m.ProviderID},
	})
}

// aboutBooking says which resolution a refusal is about, so that the review
// screen can mark it.
func aboutBooking(err error, bookingID string) error {
	e, ok := errs.As(err)
	if !ok {
		return err
	}
	details := map[string]any{"booking_id": bookingID}
	maps.Copy(details, e.Details)
	return errs.New(e.Code).WithMessage(e.Message).WithDetails(details).Wrap(e.Err)
}
