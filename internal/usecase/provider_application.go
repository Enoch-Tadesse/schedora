package usecase

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// Applying to be verified, and what is left to set up (TSP §4.12, S17).

// Application states, and the provider states they lead to.
const (
	ApplicationSubmitted = "submitted"
	ApplicationApproved  = "approved"
	ApplicationRejected  = "rejected"

	providerApplied  = "applied"
	providerVerified = "verified"
	providerRejected = "rejected"

	maxDocuments = 5
)

// EventApplicationDecided tells the owners of a business what was decided.
const EventApplicationDecided = "provider.application_decided"

// ApplicationDecidedPayload names a decided application; consumers read it.
type ApplicationDecidedPayload struct {
	ProviderID    string `json:"provider_id"`
	ApplicationID string `json:"application_id"`
}

// ApplicationView is the TSP §4.12 Application.
type ApplicationView struct {
	ID           string     `json:"id"`
	Status       string     `json:"status"`
	Reason       *string    `json:"reason"`
	MissingItems []string   `json:"missing_items"`
	SubmittedAt  time.Time  `json:"submitted_at"`
	DecidedAt    *time.Time `json:"decided_at"`
}

func applicationView(r sqlcgen.GetApplicationRow) ApplicationView {
	return ApplicationView{
		ID: r.ID, Status: r.Status, Reason: nonEmpty(r.Reason.String), MissingItems: r.MissingItems,
		SubmittedAt: r.SubmittedAt.Time.UTC(), DecidedAt: optionalTime(r.DecidedAt),
	}
}

// ApplicationInput is what an owner sends to be verified.
type ApplicationInput struct {
	DocumentIDs []string
	// BaselineNoShowRate is the share of missed appointments, in percent, over
	// the four weeks before joining.
	BaselineNoShowRate *float64
}

// SubmitApplication asks for verification (owner only, S17-T02). A rejected
// business applies again the same way.
func (s *ProviderService) SubmitApplication(ctx context.Context, c Caller, providerID string, in ApplicationInput) (ApplicationView, error) {
	documents := slices.Clone(in.DocumentIDs)
	slices.Sort(documents)
	documents = slices.Compact(documents)
	var own int64
	// Uploads belong to an account, so they are read in its scope.
	err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: c.UserID}, func(ctx context.Context, tx pgx.Tx) (err error) {
		own, err = repository.Queries(tx).CountOwnDocuments(ctx, sqlcgen.CountOwnDocumentsParams{Ids: documents, UserID: c.UserID})
		return err
	})
	if err != nil {
		return ApplicationView{}, err
	}
	var out ApplicationView
	err = s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, m Member) error {
		switch {
		case len(documents) == 0 || len(documents) > maxDocuments:
			return fieldError("document_attachment_ids", "must list 1 to 5 documents")
		case own != int64(len(documents)):
			return fieldError("document_attachment_ids", "must be files that you uploaded as verification documents")
		case in.BaselineNoShowRate != nil && (*in.BaselineNoShowRate < 0 || *in.BaselineNoShowRate > 100):
			return fieldError("baseline_no_show_rate", "must be between 0 and 100")
		}
		q := repository.Queries(tx)
		now := s.d.Clock.Now()
		if _, err := q.LockProvider(ctx, providerID); err != nil {
			return err
		}
		p, err := loadProvider(ctx, q, providerID)
		if err != nil {
			return err
		}
		latest, err := q.GetLatestApplication(ctx, providerID)
		if err != nil && !isNotFound(err) {
			return err
		}
		if err == nil && latest.Status == ApplicationSubmitted {
			return errs.New(errs.ApplicationPending)
		}
		if p.Status != providerApplied && p.Status != providerRejected {
			return errs.New(errs.InvalidTransition)
		}
		applicationID := id.New(id.ProviderApplication)
		if err := q.InsertApplication(ctx, sqlcgen.InsertApplicationParams{
			ID: applicationID, ProviderID: providerID, DocumentAttachmentIds: documents, Now: repository.Timestamptz(now),
		}); err != nil {
			return err
		}
		after := map[string]any{"status": providerApplied, "documents": len(documents)}
		if in.BaselineNoShowRate != nil {
			if err := q.SetBaselineNoShowRate(ctx, sqlcgen.SetBaselineNoShowRateParams{
				ID: providerID, Rate: *in.BaselineNoShowRate, Now: repository.Timestamptz(now),
			}); err != nil {
				return err
			}
			after["baseline_no_show_rate"] = *in.BaselineNoShowRate
		}
		if err := q.SetProviderStatus(ctx, sqlcgen.SetProviderStatusParams{
			ID: providerID, Status: providerApplied, Now: repository.Timestamptz(now),
		}); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, c, m, "application.submitted", "provider_application", applicationID,
			map[string]any{"status": p.Status}, after); err != nil {
			return err
		}
		row, err := q.GetApplication(ctx, applicationID)
		out = applicationView(row)
		return err
	})
	return out, err
}

// GetApplication returns the latest application of a business (owner only).
func (s *ProviderService) GetApplication(ctx context.Context, c Caller, providerID string) (ApplicationView, error) {
	var out ApplicationView
	err := s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, _ Member) error {
		row, err := repository.Queries(tx).GetLatestApplication(ctx, providerID)
		if err != nil {
			return notFoundOr(err)
		}
		out = applicationView(sqlcgen.GetApplicationRow(row))
		return nil
	})
	return out, err
}

// SetupItem is one step towards a bookable business.
type SetupItem struct {
	Key  string `json:"key"`
	Done bool   `json:"done"`
}

// setupItems are the steps that belong to the business rather than to the
// person setting it up.
func setupItems(ctx context.Context, q *sqlcgen.Queries, providerID string, now time.Time) (items []SetupItem, status string, err error) {
	r, err := q.GetSetupState(ctx, sqlcgen.GetSetupStateParams{ProviderID: providerID, Now: repository.Timestamptz(now)})
	if err != nil {
		return nil, "", notFoundOr(err)
	}
	items = []SetupItem{
		{"hours", r.HasOpeningHours && r.HasWorkingHours},
		{"services", r.HasServices},
		{"staff_eligibility", r.HasServices && !r.HasUnstaffedService},
		{"policy", r.HasPolicy},
	}
	if r.TakesDeposit {
		items = append(items, SetupItem{"payment_instructions", r.HasPaymentInstructions})
	}
	return items, r.Status, nil
}

// SetupChecklist lists what the owner still has to do (S17-T03). Reaching it
// takes a two-step check, so that step is always done.
func (s *ProviderService) SetupChecklist(ctx context.Context, c Caller, providerID string) ([]SetupItem, error) {
	var items []SetupItem
	var status string
	err := s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, _ Member) (err error) {
		items, status, err = setupItems(ctx, repository.Queries(tx), providerID, s.d.Clock.Now())
		return err
	})
	if err != nil {
		return nil, err
	}
	var push bool
	err = s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: c.UserID}, func(ctx context.Context, tx pgx.Tx) (err error) {
		push, err = repository.Queries(tx).HasLiveSubscription(ctx, c.UserID)
		return err
	})
	// The link opens once the business is public.
	return slices.Concat([]SetupItem{{"two_step", true}}, items, []SetupItem{{"booking_link", status == providerVerified}, {"push", push}}), err
}

// BookingLinkView is the address a business shares.
type BookingLinkView struct {
	URL      string `json:"url"`
	QRPNGURL string `json:"qr_png_url"`
}

// BookingLink returns the public address of a business and its QR code (S17-T04).
func (s *ProviderService) BookingLink(ctx context.Context, c Caller, providerID string) (BookingLinkView, error) {
	var out BookingLinkView
	err := s.inProvider(ctx, c, providerID, DeskOnly, func(ctx context.Context, tx pgx.Tx, _ Member) error {
		p, err := loadProvider(ctx, repository.Queries(tx), providerID)
		if err != nil {
			return err
		}
		out = BookingLinkView{URL: strings.TrimRight(s.d.WebBaseURL, "/") + "/p/" + p.Slug, QRPNGURL: "/qr/" + p.Slug + ".png"}
		return nil
	})
	return out, err
}
