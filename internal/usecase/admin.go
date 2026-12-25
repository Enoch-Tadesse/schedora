package usecase

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	domainauth "github.com/schedora/schedora/internal/domain/auth"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/cursor"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// The admin area: verifying businesses and deciding cases (TSP §4.18, S17).

const (
	roleAdmin = "admin"

	maxMissingItems      = 10
	maxMissingItemLength = 100
	maxRegionLength      = 80
)

// AdminDeps holds the dependencies of AdminService.
type AdminDeps struct {
	DB      *repository.DB
	Clock   clock.Clock
	Cursors *cursor.Signer
	Audit   *repository.AuditWriter
	Outbox  *repository.OutboxWriter
}

// AdminService does what only platform admins may.
type AdminService struct {
	d AdminDeps
}

// NewAdminService constructs an AdminService.
func NewAdminService(d AdminDeps) *AdminService {
	if d.Audit == nil {
		d.Audit = repository.NewAuditWriter(d.Clock)
	}
	if d.Outbox == nil {
		d.Outbox = repository.NewOutboxWriter(d.Clock)
	}
	return &AdminService{d: d}
}

// AdminScope is the row security scope of admin transactions.
func AdminScope(c Caller) repository.Scope {
	return repository.Scope{Kind: repository.ScopeAdmin, UserID: c.UserID}
}

// requireAdmin refuses everyone but an admin with a recent two-step check. To
// anyone else the admin area does not exist.
func (s *AdminService) requireAdmin(ctx context.Context, tx pgx.Tx, c Caller) error {
	u, err := repository.Queries(tx).GetUserByID(ctx, c.UserID)
	if err != nil {
		return notFoundOr(err)
	}
	if u.PlatformRole != roleAdmin || u.DeletedAt.Valid {
		return errs.New(errs.NotFound)
	}
	if !domainauth.IsMFAFresh(c.MFAVerifiedAt, s.d.Clock.Now()) {
		return errs.New(errs.MFARequired).WithDetails(map[string]any{"enrolled": u.TotpEnrolledAt.Valid})
	}
	return nil
}

func (s *AdminService) inTx(ctx context.Context, c Caller, fn func(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries) error) error {
	if c.UserID == "" {
		return errs.New(errs.Unauthenticated)
	}
	return s.d.DB.InTx(ctx, AdminScope(c), func(ctx context.Context, tx pgx.Tx) error {
		if err := s.requireAdmin(ctx, tx, c); err != nil {
			return err
		}
		return fn(ctx, tx, repository.Queries(tx))
	})
}

// CheckAdmin is run before an idempotent admin write, so that nobody else
// reaches a stored response.
func (s *AdminService) CheckAdmin(ctx context.Context, c Caller) error {
	return s.inTx(ctx, c, func(context.Context, pgx.Tx, *sqlcgen.Queries) error { return nil })
}

func (s *AdminService) audit(ctx context.Context, tx pgx.Tx, c Caller, providerID, action, targetType, targetID string, before, after map[string]any) error {
	_, err := s.d.Audit.Write(ctx, tx, repository.AuditEntry{
		ActorUserID: c.UserID, ActorRole: roleAdmin, ProviderID: providerID, Action: action,
		TargetType: targetType, TargetID: targetID, Before: before, After: after, RequestID: c.RequestID,
	})
	return err
}

// queueCursor is a place in a queue, which is worked oldest first.
type queueCursor struct {
	Queue string `json:"q"`
	At    int64  `json:"t"` // microseconds, the precision PostgreSQL stores
	ID    string `json:"i"`
}

func (s *AdminService) decodeCursor(raw, queue string) (*queueCursor, error) {
	if raw == "" {
		return nil, nil
	}
	var pos queueCursor
	if err := s.d.Cursors.Decode(raw, &pos); err != nil || pos.Queue != queue {
		return nil, fieldError("cursor", "invalid or expired")
	}
	return &pos, nil
}

// QueuesView counts what waits for an admin.
type QueuesView struct {
	Applications int64 `json:"applications"`
	Disputes     int64 `json:"disputes"`
	Reports      int64 `json:"provider_failure_reports"`
}

// Queues counts what waits for an admin.
func (s *AdminService) Queues(ctx context.Context, c Caller) (QueuesView, error) {
	var out QueuesView
	err := s.inTx(ctx, c, func(ctx context.Context, _ pgx.Tx, q *sqlcgen.Queries) error {
		row, err := q.CountQueues(ctx)
		out = QueuesView(row)
		return err
	})
	return out, err
}

// ApplicantView is a business in the queue.
type ApplicantView struct {
	ID       string `json:"id"`
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Category string `json:"category"`
	SubCity  string `json:"sub_city"`
	Region   string `json:"region"`
	Status   string `json:"status"`
}

// QueuedApplication is one application and its business.
type QueuedApplication struct {
	Application ApplicationView `json:"application"`
	Provider    ApplicantView   `json:"provider"`
}

// ApplicationsPage is a page of applications, oldest first.
type ApplicationsPage struct {
	Items      []QueuedApplication `json:"items"`
	NextCursor *string             `json:"next_cursor"`
}

// ListApplications lists the applications in one state (S17-T06).
func (s *AdminService) ListApplications(ctx context.Context, c Caller, status, rawCursor string, limit int) (ApplicationsPage, error) {
	out := ApplicationsPage{Items: []QueuedApplication{}}
	err := s.inTx(ctx, c, func(ctx context.Context, _ pgx.Tx, q *sqlcgen.Queries) error {
		if !slices.Contains([]string{ApplicationSubmitted, ApplicationApproved, ApplicationRejected}, status) {
			return fieldError("status", "must be submitted, approved or rejected")
		}
		params := sqlcgen.ListApplicationsParams{Status: status, RowLimit: int32(limit + 1)} // #nosec G115 -- limit is at most 50
		pos, err := s.decodeCursor(rawCursor, status)
		if err != nil {
			return err
		}
		if pos != nil {
			params.AfterSubmitted, params.AfterID = repository.Timestamptz(time.UnixMicro(pos.At)), pgText(pos.ID)
		}
		rows, err := q.ListApplications(ctx, params)
		if err != nil {
			return err
		}
		if len(rows) > limit {
			rows = rows[:limit]
			last := rows[limit-1]
			next, err := s.d.Cursors.Encode(queueCursor{Queue: status, At: last.SubmittedAt.Time.UnixMicro(), ID: last.ID})
			if err != nil {
				return err
			}
			out.NextCursor = &next
		}
		for _, r := range rows {
			out.Items = append(out.Items, QueuedApplication{
				Application: ApplicationView{
					ID: r.ID, Status: r.Status, Reason: nonEmpty(r.Reason.String), MissingItems: r.MissingItems,
					SubmittedAt: r.SubmittedAt.Time.UTC(), DecidedAt: optionalTime(r.DecidedAt),
				},
				Provider: ApplicantView{
					ID: r.ProviderID, Slug: r.Slug, Name: r.Name, Category: r.Category, SubCity: r.SubCity, Region: r.Region, Status: r.ProviderStatus,
				},
			})
		}
		return nil
	})
	return out, err
}

// ApplicationDetail is what an admin reads before deciding (ADM-02).
type ApplicationDetail struct {
	Application ApplicationView  `json:"application"`
	Provider    ProviderView     `json:"provider"`
	Documents   []AttachmentView `json:"documents"`
	Setup       []SetupItem      `json:"setup"`
}

// GetApplication returns one application with its documents and the state of
// the business's setup.
func (s *AdminService) GetApplication(ctx context.Context, c Caller, applicationID string) (ApplicationDetail, error) {
	var out ApplicationDetail
	err := s.inTx(ctx, c, func(ctx context.Context, _ pgx.Tx, q *sqlcgen.Queries) error {
		row, err := q.GetApplication(ctx, applicationID)
		if err != nil {
			return notFoundOr(err)
		}
		out.Application = applicationView(row)
		if out.Provider, err = loadProvider(ctx, q, row.ProviderID); err != nil {
			return err
		}
		if out.Documents, err = listFiles(ctx, q, row.DocumentAttachmentIds); err != nil {
			return err
		}
		out.Setup, _, err = setupItems(ctx, q, row.ProviderID, s.d.Clock.Now())
		return err
	})
	return out, err
}

func listFiles(ctx context.Context, q *sqlcgen.Queries, ids []string) ([]AttachmentView, error) {
	out := []AttachmentView{}
	rows, err := q.ListDocuments(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out = append(out, AttachmentView{ID: r.ID, ContentType: r.ContentType, SizeBytes: int(r.SizeBytes)})
	}
	return out, nil
}

// ApplicationDecision is an admin's answer to an application.
type ApplicationDecision struct {
	Status       string
	Reason       string
	MissingItems []string
}

func (d ApplicationDecision) clean() (ApplicationDecision, error) {
	if d.Status != ApplicationApproved && d.Status != ApplicationRejected {
		return d, fieldError("status", "must be approved or rejected")
	}
	reason, err := cleanReason(d.Reason, true)
	if err != nil {
		return d, err
	}
	d.Reason = reason
	missing := []string{}
	for _, item := range d.MissingItems {
		item = strings.TrimSpace(item)
		if item == "" || utf8.RuneCountInString(item) > maxMissingItemLength {
			return d, fieldError("missing_items", fmt.Sprintf("must each have 1 to %d characters", maxMissingItemLength))
		}
		missing = append(missing, item)
	}
	if len(missing) > maxMissingItems {
		return d, fieldError("missing_items", fmt.Sprintf("must list at most %d items", maxMissingItems))
	}
	if d.Status == ApplicationApproved && len(missing) > 0 {
		return d, fieldError("missing_items", "must be empty when approving")
	}
	d.MissingItems = missing
	return d, nil
}

// DecideApplication verifies a business or tells it what is missing (S17-T06).
// The first decision stands.
func (s *AdminService) DecideApplication(ctx context.Context, c Caller, applicationID string, d ApplicationDecision) (ApplicationView, error) {
	var out ApplicationView
	err := s.inTx(ctx, c, func(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries) error {
		d, err := d.clean()
		if err != nil {
			return err
		}
		app, err := q.GetApplication(ctx, applicationID)
		if err != nil {
			return notFoundOr(err)
		}
		// The business first, as when it applies.
		if _, err := q.LockProvider(ctx, app.ProviderID); err != nil {
			return notFoundOr(err)
		}
		status, err := q.LockApplication(ctx, applicationID)
		if err != nil {
			return err
		}
		if status != ApplicationSubmitted {
			return errs.New(errs.InvalidTransition)
		}
		p, err := loadProvider(ctx, q, app.ProviderID)
		if err != nil {
			return err
		}
		now := repository.Timestamptz(s.d.Clock.Now())
		next := sqlcgen.SetProviderStatusParams{ID: app.ProviderID, Status: providerRejected, Now: now}
		if d.Status == ApplicationApproved {
			if p.DefaultPolicyVersionID == nil {
				return errs.New(errs.SetupIncomplete)
			}
			next.Status, next.VerifiedAt = providerVerified, now
		}
		if err := q.DecideApplication(ctx, sqlcgen.DecideApplicationParams{
			ID: applicationID, Status: d.Status, ReviewerUserID: c.UserID, Reason: d.Reason, MissingItems: d.MissingItems, Now: now,
		}); err != nil {
			return err
		}
		if err := q.SetProviderStatus(ctx, next); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, c, app.ProviderID, "application."+d.Status, "provider_application", applicationID,
			map[string]any{"status": status, "provider_status": p.Status},
			map[string]any{"status": d.Status, "provider_status": next.Status, "reason": d.Reason, "missing_items": d.MissingItems},
		); err != nil {
			return err
		}
		if _, err := s.d.Outbox.Write(ctx, tx, "provider", app.ProviderID, nil, EventApplicationDecided,
			ApplicationDecidedPayload{ProviderID: app.ProviderID, ApplicationID: applicationID}); err != nil {
			return err
		}
		if d.Status == ApplicationApproved { // it is searchable from now on
			if err := emitAvailabilityChanged(ctx, tx, s.d.Outbox, app.ProviderID, nil, nil); err != nil {
				return err
			}
		}
		row, err := q.GetApplication(ctx, applicationID)
		out = applicationView(row)
		return err
	})
	return out, err
}

// GetProvider returns a business as its owner sees it (S17-T08).
func (s *AdminService) GetProvider(ctx context.Context, c Caller, providerID string) (ProviderView, error) {
	var out ProviderView
	err := s.inTx(ctx, c, func(ctx context.Context, _ pgx.Tx, q *sqlcgen.Queries) (err error) {
		out, err = loadProvider(ctx, q, providerID)
		return err
	})
	return out, err
}

// PlacingInput corrects where a business is listed.
type PlacingInput struct {
	Category *string
	Region   *string
	Reason   string
}

// CorrectProvider changes the category or region of a business (S17-T07).
func (s *AdminService) CorrectProvider(ctx context.Context, c Caller, providerID string, in PlacingInput) (ProviderView, error) {
	var out ProviderView
	err := s.inTx(ctx, c, func(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries) error {
		reason, err := cleanReason(in.Reason, true)
		if err != nil {
			return err
		}
		if in.Category == nil && in.Region == nil {
			return fieldError("category", "or region is required")
		}
		if _, err := q.LockProvider(ctx, providerID); err != nil {
			return notFoundOr(err)
		}
		if out, err = loadProvider(ctx, q, providerID); err != nil {
			return err
		}
		next := sqlcgen.SetProviderPlacingParams{
			ID: providerID, Category: out.Category, Region: out.Region, Now: repository.Timestamptz(s.d.Clock.Now()),
		}
		before, after := map[string]any{}, map[string]any{"reason": reason}
		if in.Category != nil && *in.Category != out.Category {
			if !provider.ValidCategory(*in.Category) {
				return fieldError("category", "must be one of "+strings.Join(provider.Categories, ", "))
			}
			next.Category = *in.Category
			before["category"], after["category"] = out.Category, next.Category
		}
		if in.Region != nil && strings.TrimSpace(*in.Region) != out.Region {
			next.Region = strings.TrimSpace(*in.Region)
			if n := utf8.RuneCountInString(next.Region); n < 1 || n > maxRegionLength {
				return fieldError("region", fmt.Sprintf("must be 1 to %d characters", maxRegionLength))
			}
			before["region"], after["region"] = out.Region, next.Region
		}
		if len(before) == 0 {
			return nil
		}
		if err := q.SetProviderPlacing(ctx, next); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, c, providerID, "provider.corrected", "provider", providerID, before, after); err != nil {
			return err
		}
		out, err = loadProvider(ctx, q, providerID)
		return err
	})
	return out, err
}
