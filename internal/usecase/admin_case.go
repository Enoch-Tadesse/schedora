package usecase

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// Deciding disputes and provider-failure reports (TSP §4.18, §5.8). The
// decision, the booking, the strike, the deposit and the reliability of the
// business change in one transaction.

// Case types that have a queue.
const (
	CaseDispute = "dispute"
	CaseReport  = "provider_failure_report"

	caseOpen     = "open"
	caseResolved = "resolved"

	// strikeWithdrawn is shown to the customer beside a voided strike.
	strikeWithdrawn = "Decided in your favour"

	caseHistoryLimit = 50
)

// CasePerson is the customer of a case.
type CasePerson struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

// CaseView is the TSP §4.18 Case.
type CaseView struct {
	ID        string      `json:"id"`
	Type      string      `json:"type"`
	BookingID string      `json:"booking_id"`
	Provider  ProviderRef `json:"provider"`
	Customer  CasePerson  `json:"customer"`
	OpenedAt  time.Time   `json:"opened_at"`
	AgeHours  int         `json:"age_hours"`
	Status    string      `json:"status"`
}

// ProviderRef names a business.
type ProviderRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// CasesPage is a page of cases, oldest first.
type CasesPage struct {
	Items      []CaseView `json:"items"`
	NextCursor *string    `json:"next_cursor"`
}

// ListCases lists the cases of one type, open or resolved.
func (s *AdminService) ListCases(ctx context.Context, c Caller, caseType, status, rawCursor string, limit int) (CasesPage, error) {
	out := CasesPage{Items: []CaseView{}}
	err := s.inTx(ctx, c, func(ctx context.Context, _ pgx.Tx, q *sqlcgen.Queries) error {
		if caseType != CaseDispute && caseType != CaseReport {
			return fieldError("type", "must be dispute or provider_failure_report")
		}
		if status != caseOpen && status != caseResolved {
			return fieldError("status", "must be open or resolved")
		}
		params := sqlcgen.ListCasesParams{CaseType: caseType, Open: status == caseOpen, RowLimit: int32(limit + 1)} // #nosec G115 -- limit is at most 50
		queue := caseType + ":" + status
		pos, err := s.decodeCursor(rawCursor, queue)
		if err != nil {
			return err
		}
		if pos != nil {
			params.AfterOpened, params.AfterID = repository.Timestamptz(time.UnixMicro(pos.At)), pgText(pos.ID)
		}
		rows, err := q.ListCases(ctx, params)
		if err != nil {
			return err
		}
		if len(rows) > limit {
			rows = rows[:limit]
			last := rows[limit-1]
			next, err := s.d.Cursors.Encode(queueCursor{Queue: queue, At: last.OpenedAt.Time.UnixMicro(), ID: last.ID})
			if err != nil {
				return err
			}
			out.NextCursor = &next
		}
		for _, r := range rows {
			out.Items = append(out.Items, CaseView{
				ID: r.ID, Type: r.CaseType, BookingID: r.BookingID, Status: r.Status, OpenedAt: r.OpenedAt.Time.UTC(),
				AgeHours: ageHours(r.OpenedAt.Time, s.d.Clock.Now()),
				Provider: ProviderRef{ID: r.ProviderID, Name: r.ProviderName},
				Customer: CasePerson{ID: r.UserID, DisplayName: r.CustomerName},
			})
		}
		return nil
	})
	return out, err
}

func ageHours(since, now time.Time) int { return max(int(now.Sub(since)/time.Hour), 0) }

// CaseDetail is everything an admin reads before deciding a case.
type CaseDetail struct {
	Case     CaseView           `json:"case"`
	Booking  BookingView        `json:"booking"`
	History  []HistoryEntryView `json:"history"`
	Dispute  *DisputeView       `json:"dispute"`
	Report   *ReportView        `json:"report"`
	Evidence []AttachmentView   `json:"evidence"`
	// Outcomes are the decisions that fit the booking.
	Outcomes []string `json:"outcomes"`
}

// GetCase returns one case with its booking, history and evidence.
func (s *AdminService) GetCase(ctx context.Context, c Caller, caseType, caseID string) (CaseDetail, error) {
	out := CaseDetail{History: []HistoryEntryView{}, Outcomes: []string{}}
	err := s.inTx(ctx, c, func(ctx context.Context, _ pgx.Tx, q *sqlcgen.Queries) error {
		var files []string
		now := s.d.Clock.Now()
		switch caseType {
		case CaseDispute:
			row, err := q.GetDispute(ctx, caseID)
			if err != nil {
				return notFoundOr(err)
			}
			d := disputeView(sqlcgen.ListBookingDisputesRow(row))
			out.Dispute, files = &d, row.AttachmentIds
			out.Case = CaseView{ID: d.ID, BookingID: d.BookingID, OpenedAt: d.CreatedAt, Status: d.Status}
		case CaseReport:
			row, err := q.GetReport(ctx, caseID)
			if err != nil {
				return notFoundOr(err)
			}
			r := reportView(sqlcgen.GetBookingReportRow(row))
			out.Report, files = &r, row.AttachmentIds
			out.Case = CaseView{ID: r.ID, BookingID: r.BookingID, OpenedAt: r.CreatedAt, Status: r.Status}
		default:
			return errs.New(errs.NotFound)
		}
		out.Case.Type, out.Case.AgeHours = caseType, ageHours(out.Case.OpenedAt, now)

		parties, err := q.GetCaseParties(ctx, out.Case.BookingID)
		if err != nil {
			return err
		}
		out.Case.Provider = ProviderRef{ID: parties.ProviderID, Name: parties.ProviderName}
		out.Case.Customer = CasePerson{ID: parties.CustomerID.String, DisplayName: parties.CustomerName.String}

		row, err := q.GetBooking(ctx, out.Case.BookingID)
		if err != nil {
			return err
		}
		if out.Booking, err = bookingView(row, now); err != nil {
			return err
		}
		if out.Case.Status == caseOpen {
			out.Outcomes = openOutcomes(caseType, booking.Status(out.Booking.Status))
		}
		history, err := q.ListBookingHistory(ctx, sqlcgen.ListBookingHistoryParams{BookingID: out.Case.BookingID, RowLimit: caseHistoryLimit})
		if err != nil {
			return err
		}
		for _, h := range history {
			out.History = append(out.History, historyView(h, actorName(out.Booking, h.ActorRole)))
		}
		out.Evidence, err = listFiles(ctx, q, files)
		return err
	})
	return out, err
}

func openOutcomes(caseType string, s booking.Status) []string {
	if caseType == CaseReport {
		return []string{booking.ReportUpheld, booking.ReportRejected}
	}
	out := []string{}
	for _, o := range []string{booking.OutcomeCompleted, booking.OutcomeProviderNoShow, booking.OutcomePenaltyRemoved, booking.OutcomeUpheld} {
		if booking.OutcomeFits(o, s) {
			out = append(out, o)
		}
	}
	return out
}

// CaseDecision is an admin's decision about a case.
type CaseDecision struct {
	Outcome string
	Note    string
}

// caseBooking locks the booking of a case. The customer's lock comes first, so
// that the settlement job and the customer's own changes wait.
func caseBooking(ctx context.Context, q *sqlcgen.Queries, bookingID string, now time.Time) (lockedBooking, error) {
	parties, err := q.GetCaseParties(ctx, bookingID)
	if err != nil {
		return lockedBooking{}, err
	}
	if parties.CustomerID.Valid {
		if err := q.LockCustomer(ctx, parties.CustomerID.String); err != nil {
			return lockedBooking{}, err
		}
	}
	return lockBooking(ctx, q, bookingID, now)
}

// ResolveDispute decides a dispute (TSP §5.8). The first decision stands.
func (s *AdminService) ResolveDispute(ctx context.Context, tx pgx.Tx, c Caller, disputeID string, r CaseDecision) (DisputeView, error) {
	if err := s.requireAdmin(ctx, tx, c); err != nil {
		return DisputeView{}, err
	}
	note, err := caseText("note", r.Note)
	if err != nil {
		return DisputeView{}, err
	}
	q := repository.Queries(tx)
	now := s.d.Clock.Now()
	d, err := q.GetDispute(ctx, disputeID)
	if err != nil {
		return DisputeView{}, notFoundOr(err)
	}
	b, err := caseBooking(ctx, q, d.BookingID, now)
	if err != nil {
		return DisputeView{}, err
	}
	status, err := q.LockDispute(ctx, disputeID)
	if err != nil {
		return DisputeView{}, err
	}
	if status != caseOpen {
		return DisputeView{}, errs.New(errs.InvalidTransition)
	}
	if !booking.OutcomeFits(r.Outcome, b.status) {
		return DisputeView{}, fieldError("outcome", "does not fit this booking")
	}
	if err := q.ResolveDispute(ctx, sqlcgen.ResolveDisputeParams{
		ID: disputeID, Outcome: r.Outcome, Note: note, UserID: c.UserID, Now: repository.Timestamptz(now),
	}); err != nil {
		return DisputeView{}, fmt.Errorf("resolve dispute: %w", err)
	}

	closed := closedCase{
		id: disputeID, idField: "dispute_id", targetType: "dispute", outcome: r.Outcome, note: note,
		action: "dispute_resolved", event: EventBookingDisputeResolved, to: b.status, liftsPenalty: r.Outcome != booking.OutcomeUpheld,
	}
	switch r.Outcome {
	case booking.OutcomeCompleted:
		closed.to = booking.Completed
	case booking.OutcomeProviderNoShow:
		closed.to = booking.ProviderNoShow
	}
	if err := s.closeCase(ctx, tx, c, b, closed, now); err != nil {
		return DisputeView{}, err
	}
	if r.Outcome == booking.OutcomeUpheld {
		// No need to wait for the job: the penalty is final now.
		ps, err := repository.LoadSettings(ctx, tx)
		if err != nil {
			return DisputeView{}, err
		}
		if _, err := SettlePenalty(ctx, tx, s.d.Outbox, DuePenalty{BookingID: b.ID, accountID: b.BookingAccountID.String}, ps.StrikeBlockThreshold, now); err != nil {
			return DisputeView{}, err
		}
	}
	if d, err = q.GetDispute(ctx, disputeID); err != nil {
		return DisputeView{}, err
	}
	return disputeView(sqlcgen.ListBookingDisputesRow(d)), nil
}

// ResolveReport decides a provider-failure report (TSP §5.8).
func (s *AdminService) ResolveReport(ctx context.Context, tx pgx.Tx, c Caller, reportID string, r CaseDecision) (ReportView, error) {
	if err := s.requireAdmin(ctx, tx, c); err != nil {
		return ReportView{}, err
	}
	if r.Outcome != booking.ReportUpheld && r.Outcome != booking.ReportRejected {
		return ReportView{}, fieldError("outcome", "must be upheld or rejected")
	}
	note, err := caseText("note", r.Note)
	if err != nil {
		return ReportView{}, err
	}
	q := repository.Queries(tx)
	now := s.d.Clock.Now()
	rep, err := q.GetReport(ctx, reportID)
	if err != nil {
		return ReportView{}, notFoundOr(err)
	}
	b, err := caseBooking(ctx, q, rep.BookingID, now)
	if err != nil {
		return ReportView{}, err
	}
	status, err := q.LockReport(ctx, reportID)
	if err != nil {
		return ReportView{}, err
	}
	if status != caseOpen {
		return ReportView{}, errs.New(errs.InvalidTransition)
	}
	if err := q.ResolveReport(ctx, sqlcgen.ResolveReportParams{
		ID: reportID, Status: r.Outcome, Note: note, UserID: c.UserID, Now: repository.Timestamptz(now),
	}); err != nil {
		return ReportView{}, fmt.Errorf("resolve report: %w", err)
	}
	if r.Outcome == booking.ReportUpheld {
		if err := s.settleOpenDispute(ctx, tx, c, b, note, now); err != nil {
			return ReportView{}, err
		}
	}
	if err := s.closeCase(ctx, tx, c, b, closedCase{
		id: reportID, idField: "report_id", targetType: "provider_failure_report", outcome: r.Outcome, note: note,
		action: "report_resolved", event: EventBookingReportResolved,
		to:           booking.AfterReport(r.Outcome, b.status, !now.Before(b.EndAt.Time)),
		liftsPenalty: r.Outcome == booking.ReportUpheld, providerFailed: r.Outcome == booking.ReportUpheld,
	}, now); err != nil {
		return ReportView{}, err
	}
	if rep, err = q.GetReport(ctx, reportID); err != nil {
		return ReportView{}, err
	}
	return reportView(sqlcgen.GetBookingReportRow(rep)), nil
}

// settleOpenDispute ends the dispute about a penalty that an upheld report
// lifts: there is nothing left to decide.
func (s *AdminService) settleOpenDispute(ctx context.Context, tx pgx.Tx, c Caller, b lockedBooking, note string, now time.Time) error {
	q := repository.Queries(tx)
	disputeID, err := q.GetOpenDispute(ctx, b.ID)
	if isNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find open dispute: %w", err)
	}
	if err := q.ResolveDispute(ctx, sqlcgen.ResolveDisputeParams{
		ID: disputeID, Outcome: booking.OutcomePenaltyRemoved, Note: note, UserID: c.UserID, Now: repository.Timestamptz(now),
	}); err != nil {
		return fmt.Errorf("resolve dispute: %w", err)
	}
	return s.audit(ctx, tx, c, b.ProviderID, "dispute.resolved", "dispute", disputeID,
		map[string]any{"status": caseOpen, "booking_status": b.status}, map[string]any{"outcome": booking.OutcomePenaltyRemoved, "note": note})
}

// closedCase is what a decision does to its booking.
type closedCase struct {
	id, idField, targetType string
	outcome, note           string
	action, event           string
	to                      booking.Status
	liftsPenalty            bool
	// providerFailed counts against the business; so does ending as
	// provider_no_show.
	providerFailed bool
}

func (s *AdminService) closeCase(ctx context.Context, tx pgx.Tx, c Caller, b lockedBooking, d closedCase, now time.Time) error {
	q := repository.Queries(tx)
	d.providerFailed = d.providerFailed || d.to == booking.ProviderNoShow
	payment, entry := b.PaymentStatus, ""
	// A service that took place keeps its deposit.
	if d.liftsPenalty && d.to != booking.Completed {
		payment, entry = booking.EndPending(b.PaymentStatus)
	}
	if d.liftsPenalty {
		if err := q.VoidStrike(ctx, sqlcgen.VoidStrikeParams{BookingID: b.ID, Reason: strikeWithdrawn, Now: repository.Timestamptz(now)}); err != nil {
			return fmt.Errorf("void strike: %w", err)
		}
	}

	by := actorInfo{c.UserID, booking.ActorAdmin, c.RequestID}
	if d.to != b.status {
		if !booking.CanMove(b.status, d.to, booking.ActorAdmin) {
			return errs.New(errs.InvalidTransition)
		}
		// Moving also ends the penalty.
		if err := moveBooking(ctx, tx, s.d.Outbox, b, statusChange{
			to: d.to, action: d.action, event: d.event, payment: payment, ledger: entry,
		}, by, now); err != nil {
			return err
		}
	} else if err := s.keepStatus(ctx, tx, b, d, payment, entry, by, now); err != nil {
		return err
	}

	if d.providerFailed {
		if err := q.InsertReliabilityEvent(ctx, sqlcgen.InsertReliabilityEventParams{
			ID: id.New(id.ReliabilityEvent), ProviderID: b.ProviderID, BookingID: pgText(b.ID),
			Kind: provider.ReliabilityNoShow, Weight: provider.ReliabilityWeights[provider.ReliabilityNoShow], Now: repository.Timestamptz(now),
		}); err != nil {
			return fmt.Errorf("insert reliability event: %w", err)
		}
		if err := emitReliabilityChanged(ctx, tx, s.d.Outbox, b.ProviderID); err != nil {
			return err
		}
	}
	return s.audit(ctx, tx, c, b.ProviderID, d.targetType+".resolved", d.targetType, d.id,
		map[string]any{"status": caseOpen, "booking_status": b.status, "payment_status": b.PaymentStatus},
		map[string]any{"outcome": d.outcome, "note": d.note, "booking_status": d.to, "payment_status": payment})
}

// keepStatus records a decision that leaves the booking's status as it is,
// lifting the penalty where there was one.
func (s *AdminService) keepStatus(ctx context.Context, tx pgx.Tx, b lockedBooking, d closedCase, payment, entry string, by actorInfo, now time.Time) error {
	q := repository.Queries(tx)
	version := b.Version
	if d.liftsPenalty && (b.PenaltyAppliedAt.Valid || payment != b.PaymentStatus) {
		var err error
		if version, err = q.RemovePenalty(ctx, sqlcgen.RemovePenaltyParams{ID: b.ID, PaymentStatus: payment, Now: repository.Timestamptz(now)}); err != nil {
			return fmt.Errorf("remove penalty: %w", err)
		}
		if entry != "" {
			if err := q.InsertLedgerEntry(ctx, sqlcgen.InsertLedgerEntryParams{
				ID: id.New(id.LedgerEntry), ProviderID: b.ProviderID, BookingID: b.ID, EntryType: entry,
				AmountMinor: b.snap.DepositMinor, Currency: b.snap.Currency, Now: repository.Timestamptz(now),
			}); err != nil {
				return err
			}
		}
	}
	// Without the note: the business reads this history.
	if err := writeHistory(ctx, q, historyEntry{
		bookingID: b.ID, providerID: b.ProviderID, actorUserID: by.userID, actorRole: string(by.role), action: d.action,
		before: map[string]any{"payment_status": b.PaymentStatus},
		after:  map[string]any{d.idField: d.id, "outcome": d.outcome, "payment_status": payment}, requestID: by.requestID,
	}, now); err != nil {
		return err
	}
	return emitBooking(ctx, tx, s.d.Outbox, d.event, b.ID, b.ProviderID, b.status, version)
}
