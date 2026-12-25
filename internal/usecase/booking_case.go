package usecase

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// Disputes, provider-failure reports and strikes of a customer (TSP §4.9).

const (
	minCaseText   = 10
	maxCaseText   = 2000
	maxCaseFiles  = 5
	caseTextRange = "must be 10 to 2000 characters"
)

// DisputeView is the TSP §4.9 Dispute.
type DisputeView struct {
	ID             string     `json:"id"`
	BookingID      string     `json:"booking_id"`
	ClaimType      string     `json:"claim_type"`
	Reason         string     `json:"reason"`
	AttachmentIDs  []string   `json:"attachment_ids"`
	Status         string     `json:"status"`
	Outcome        *string    `json:"outcome"`
	ResolutionNote *string    `json:"resolution_note"`
	CreatedAt      time.Time  `json:"created_at"`
	ResolvedAt     *time.Time `json:"resolved_at"`
}

// ReportView is the TSP §4.9 Report.
type ReportView struct {
	ID             string     `json:"id"`
	BookingID      string     `json:"booking_id"`
	Description    string     `json:"description"`
	AttachmentIDs  []string   `json:"attachment_ids"`
	Status         string     `json:"status"`
	ResolutionNote *string    `json:"resolution_note"`
	CreatedAt      time.Time  `json:"created_at"`
	ResolvedAt     *time.Time `json:"resolved_at"`
}

// DisputeRequest is a customer's case against a penalty.
type DisputeRequest struct {
	ClaimType     string
	Reason        string
	AttachmentIDs []string
}

// OpenDispute contests a no-show or a late-cancellation penalty within 48
// hours (S10-T07). While it is open the penalty does not settle. The
// customer's lock keeps the settlement job from deciding at the same moment.
func (s *BookingService) OpenDispute(ctx context.Context, tx pgx.Tx, c Caller, bookingID string, r DisputeRequest) (DisputeView, error) {
	reason, err := caseText("reason", r.Reason)
	if err != nil {
		return DisputeView{}, err
	}
	switch r.ClaimType {
	case booking.ClaimAttendedServed, booking.ClaimAttendedProviderAbsent, booking.ClaimPenaltyIncorrect:
	default:
		return DisputeView{}, fieldError("claim_type", "must be attended_served, attended_provider_absent or penalty_incorrect")
	}
	q := repository.Queries(tx)
	now := s.d.Clock.Now()
	if err := q.LockCustomer(ctx, c.UserID); err != nil {
		return DisputeView{}, err
	}
	b, err := s.lockOwnBooking(ctx, q, c.UserID, bookingID, now)
	if err != nil {
		return DisputeView{}, err
	}
	if !b.PenaltyAppliedAt.Valid || (b.status != booking.NoShow && b.status != booking.Cancelled) {
		return DisputeView{}, errs.New(errs.InvalidTransition)
	}
	existing, err := q.ListBookingDisputes(ctx, bookingID)
	if err != nil {
		return DisputeView{}, err
	}
	if len(existing) > 0 {
		return DisputeView{}, errs.New(errs.DisputeExists)
	}
	// The worker's clock may be ahead of this one: what it settled is final.
	final, err := q.HasFinalStrike(ctx, bookingID)
	if err != nil {
		return DisputeView{}, err
	}
	if final || b.PaymentStatus == booking.PaymentForfeited || !booking.DisputeOpen(b.PenaltyAppliedAt.Time, now) {
		return DisputeView{}, errs.New(errs.DisputeWindowClosed)
	}
	if !booking.ClaimFits(r.ClaimType, b.status) {
		return DisputeView{}, fieldError("claim_type", "does not fit a cancelled booking")
	}
	files, err := ownEvidence(ctx, q, c.UserID, r.AttachmentIDs)
	if err != nil {
		return DisputeView{}, err
	}
	disputeID := id.New(id.Dispute)
	if err := q.InsertDispute(ctx, sqlcgen.InsertDisputeParams{
		ID: disputeID, BookingID: bookingID, UserID: c.UserID, ClaimType: r.ClaimType, Reason: reason, AttachmentIds: files,
		WindowEndsAt: repository.Timestamptz(booking.DisputeUntil(b.PenaltyAppliedAt.Time)), Now: repository.Timestamptz(now),
	}); err != nil {
		return DisputeView{}, fmt.Errorf("insert dispute: %w", err)
	}
	if err := s.recordCase(ctx, tx, c, b, "dispute_opened", EventBookingDisputed, map[string]any{"dispute_id": disputeID}, now); err != nil {
		return DisputeView{}, err
	}
	rows, err := q.ListBookingDisputes(ctx, bookingID)
	if err != nil {
		return DisputeView{}, err
	}
	return disputeView(rows[0]), nil
}

// recordCase notes in the booking's history that a case was opened, without
// its text: the business reads this history.
func (s *BookingService) recordCase(ctx context.Context, tx pgx.Tx, c Caller, b lockedBooking, action, event string, after map[string]any, now time.Time) error {
	if err := writeHistory(ctx, repository.Queries(tx), historyEntry{
		bookingID: b.ID, providerID: b.ProviderID, actorUserID: c.UserID, actorRole: string(booking.ActorCustomer),
		action: action, after: after, requestID: c.RequestID,
	}, now); err != nil {
		return err
	}
	return emitBooking(ctx, tx, s.d.Outbox, event, b.ID, b.ProviderID, b.status, b.Version)
}

func disputeView(r sqlcgen.ListBookingDisputesRow) DisputeView {
	return DisputeView{
		ID: r.ID, BookingID: r.BookingID, ClaimType: r.ClaimType, Reason: r.Reason, AttachmentIDs: r.AttachmentIds,
		Status: r.Status, Outcome: nonEmpty(r.Outcome.String), ResolutionNote: nonEmpty(r.ResolutionNote.String),
		CreatedAt: r.CreatedAt.Time.UTC(), ResolvedAt: optionalTime(r.ResolvedAt),
	}
}

// ListDisputes returns the dispute of a booking of the caller, if any.
func (s *BookingService) ListDisputes(ctx context.Context, customerID, bookingID string) ([]DisputeView, error) {
	out := []DisputeView{}
	err := s.ownCases(ctx, customerID, bookingID, func(ctx context.Context, q *sqlcgen.Queries) error {
		rows, err := q.ListBookingDisputes(ctx, bookingID)
		for _, r := range rows {
			out = append(out, disputeView(r))
		}
		return err
	})
	return out, err
}

// ListReports returns the provider-failure report of a booking of the caller,
// if any.
func (s *BookingService) ListReports(ctx context.Context, customerID, bookingID string) ([]ReportView, error) {
	out := []ReportView{}
	err := s.ownCases(ctx, customerID, bookingID, func(ctx context.Context, q *sqlcgen.Queries) error {
		r, err := q.GetBookingReport(ctx, bookingID)
		if isNotFound(err) {
			return nil
		}
		if err == nil {
			out = append(out, reportView(r))
		}
		return err
	})
	return out, err
}

// ownCases reads the cases of a booking for the account that booked it.
func (s *BookingService) ownCases(ctx context.Context, customerID, bookingID string, read func(context.Context, *sqlcgen.Queries) error) error {
	return s.asCustomer(ctx, customerID, func(ctx context.Context, q *sqlcgen.Queries) error {
		place, err := q.GetBookingPlace(ctx, bookingID)
		if err != nil {
			return notFoundOr(err)
		}
		if place.BookingAccountID.String != customerID {
			return errs.New(errs.NotFound)
		}
		return read(ctx, q)
	})
}

// ReportFailure says that the business did not serve the customer (S10-T08).
// While the report is open the booking cannot become a no-show, and it is not
// completed automatically.
func (s *BookingService) ReportFailure(ctx context.Context, tx pgx.Tx, c Caller, bookingID, description string, attachmentIDs []string) (ReportView, error) {
	description, err := caseText("description", description)
	if err != nil {
		return ReportView{}, err
	}
	q := repository.Queries(tx)
	now := s.d.Clock.Now()
	b, err := s.lockOwnBooking(ctx, q, c.UserID, bookingID, now)
	if err != nil {
		return ReportView{}, err
	}
	_, err = q.GetBookingReport(ctx, bookingID)
	if err == nil {
		return ReportView{}, errs.New(errs.ReportExists)
	}
	if !isNotFound(err) {
		return ReportView{}, err
	}
	if b.status != booking.Confirmed && b.status != booking.Completed {
		return ReportView{}, errs.New(errs.InvalidTransition)
	}
	if !(booking.Times{Start: b.StartAt.Time, End: b.EndAt.Time}).ReportOpen(now) {
		return ReportView{}, errs.New(errs.ReportWindowClosed)
	}
	files, err := ownEvidence(ctx, q, c.UserID, attachmentIDs)
	if err != nil {
		return ReportView{}, err
	}
	reportID := id.New(id.ProviderFailureReport)
	if err := q.InsertProviderFailureReport(ctx, sqlcgen.InsertProviderFailureReportParams{
		ID: reportID, BookingID: bookingID, UserID: c.UserID, Description: description, AttachmentIds: files,
		Now: repository.Timestamptz(now),
	}); err != nil {
		return ReportView{}, fmt.Errorf("insert provider failure report: %w", err)
	}
	if err := s.recordCase(ctx, tx, c, b, "report_opened", EventBookingFailureReported, map[string]any{"report_id": reportID}, now); err != nil {
		return ReportView{}, err
	}
	r, err := q.GetBookingReport(ctx, bookingID)
	if err != nil {
		return ReportView{}, err
	}
	return reportView(r), nil
}

func reportView(r sqlcgen.GetBookingReportRow) ReportView {
	return ReportView{
		ID: r.ID, BookingID: r.BookingID, Description: r.Description, AttachmentIDs: r.AttachmentIds, Status: r.Status,
		ResolutionNote: nonEmpty(r.ResolutionNote.String), CreatedAt: r.CreatedAt.Time.UTC(), ResolvedAt: optionalTime(r.ResolvedAt),
	}
}

func caseText(field, text string) (string, error) {
	text = strings.TrimSpace(text)
	if n := utf8.RuneCountInString(text); n < minCaseText || n > maxCaseText {
		return "", fieldError(field, caseTextRange)
	}
	return text, nil
}

// ownEvidence checks that the files are the customer's own uploads.
func ownEvidence(ctx context.Context, q *sqlcgen.Queries, userID string, ids []string) ([]string, error) {
	files := make([]string, 0, len(ids))
	for _, f := range ids {
		if !slices.Contains(files, f) {
			files = append(files, f)
		}
	}
	if len(files) > maxCaseFiles {
		return nil, fieldError("attachment_ids", fmt.Sprintf("must list at most %d files", maxCaseFiles))
	}
	if len(files) == 0 {
		return files, nil
	}
	n, err := q.CountOwnEvidence(ctx, sqlcgen.CountOwnEvidenceParams{Ids: files, UserID: userID})
	if err != nil {
		return nil, err
	}
	if n != int64(len(files)) {
		return nil, fieldError("attachment_ids", "must be files you uploaded as evidence")
	}
	return files, nil
}

// StrikeView is the TSP §4.9 Strike.
type StrikeView struct {
	ID           string    `json:"id"`
	BookingID    *string   `json:"booking_id"`
	Status       string    `json:"status"`
	ActivatesAt  time.Time `json:"activates_at"`
	ExpiresAt    time.Time `json:"expires_at"`
	VoidedReason *string   `json:"voided_reason"`
}

// StrikesView is GET /v1/me/strikes.
type StrikesView struct {
	ActiveCount int          `json:"active_count"`
	Items       []StrikeView `json:"items"`
}

// Strikes lists the customer's strikes, newest first (S10-T09).
func (s *BookingService) Strikes(ctx context.Context, customerID string) (StrikesView, error) {
	out := StrikesView{Items: []StrikeView{}}
	err := s.asCustomer(ctx, customerID, func(ctx context.Context, q *sqlcgen.Queries) error {
		rows, err := q.ListOwnStrikes(ctx, sqlcgen.ListOwnStrikesParams{
			UserID: customerID, Now: repository.Timestamptz(s.d.Clock.Now()),
		})
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.Status == "active" {
				out.ActiveCount++
			}
			out.Items = append(out.Items, StrikeView{
				ID: r.ID, BookingID: nonEmpty(r.BookingID.String), Status: r.Status, ActivatesAt: r.ActivatesAt.Time.UTC(),
				ExpiresAt: r.ExpiresAt.Time.UTC(), VoidedReason: nonEmpty(r.VoidedReason.String),
			})
		}
		return nil
	})
	return out, err
}
