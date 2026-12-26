package usecase

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	domainauth "github.com/schedora/schedora/internal/domain/auth"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/cursor"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// SettingsGetter returns the platform limits.
type SettingsGetter interface {
	Get(ctx context.Context) (repository.PlatformSettings, error)
}

// ProviderDeps holds the dependencies of ProviderService.
type ProviderDeps struct {
	DB       *repository.DB
	Clock    clock.Clock
	Logger   *slog.Logger
	Settings SettingsGetter
	Cursors  *cursor.Signer
	Audit    *repository.AuditWriter
	// Outbox records availability changes (cache.bump, next_open_slots.refresh).
	Outbox *repository.OutboxWriter
	// WebBaseURL builds invite links, e.g. https://schedora.et.
	WebBaseURL string
	// VerifiedPhoneAvailable is the decision-30 feature flag.
	VerifiedPhoneAvailable bool
}

// ProviderService runs provider setup: business creation and settings, team
// and invites, staff calendars, services, options and policies (TSP §4.12,
// §4.13, §4.16).
type ProviderService struct {
	d ProviderDeps
}

// NewProviderService constructs a ProviderService.
func NewProviderService(d ProviderDeps) *ProviderService {
	if d.Logger == nil {
		d.Logger = slog.New(slog.DiscardHandler)
	}
	if d.Audit == nil {
		d.Audit = repository.NewAuditWriter(d.Clock)
	}
	if d.Outbox == nil {
		d.Outbox = repository.NewOutboxWriter(d.Clock)
	}
	return &ProviderService{d: d}
}

// Caller is the signed-in user behind a request.
type Caller struct {
	UserID        string
	MFAVerifiedAt *time.Time
	RequestID     string
}

// Access is who may call a provider route (TSP §6.1).
type Access int

// Access levels.
const (
	// AnyMember lets owners, receptionists and staff in.
	AnyMember Access = iota + 1
	// OwnerOnly lets owners in; everyone else gets 404.
	OwnerOnly
	// DeskOnly lets owners and receptionists in.
	DeskOnly
)

// Member is the caller's live membership, resolved on every provider request.
type Member struct {
	ID         string
	ProviderID string
	UserID     string
	Role       string
	StaffID    string
}

// IsOwner reports whether the member is an owner.
func (m Member) IsOwner() bool { return m.Role == provider.RoleOwner }

// errMFANeeded marks an owner without a recent TOTP check; inProviderTx turns it
// into 401 MFA_REQUIRED with details.enrolled once the transaction is closed.
var errMFANeeded = errors.New("usecase: owner needs a recent two-step verification")

// resolveMember is the membership resolver (S04-T03). Inside a provider-scoped
// transaction it reads the caller's live membership for providerID, applies
// the role rule and the owner MFA rule, and narrows staff-role callers to
// their own calendar. Callers outside the rule get 404 NOT_FOUND.
func resolveMember(ctx context.Context, tx pgx.Tx, c Caller, providerID string, access Access, now time.Time) (Member, error) {
	row, err := repository.Queries(tx).GetLiveMembership(ctx, sqlcgen.GetLiveMembershipParams{
		ProviderID: providerID,
		UserID:     c.UserID,
	})
	if err != nil {
		return Member{}, notFoundOr(err)
	}
	m := Member{
		ID:         row.ID,
		ProviderID: row.ProviderID,
		UserID:     row.UserID,
		Role:       row.Role,
		StaffID:    row.StaffID.String,
	}
	if (access == OwnerOnly && !m.IsOwner()) || (access == DeskOnly && m.Role == provider.RoleStaff) {
		return Member{}, errs.New(errs.NotFound)
	}
	if m.IsOwner() && !domainauth.IsMFAFresh(c.MFAVerifiedAt, now) {
		return Member{}, errMFANeeded
	}
	if m.Role == provider.RoleStaff {
		if err := repository.NarrowToStaff(ctx, tx, m.StaffID); err != nil {
			return Member{}, err
		}
	}
	return m, nil
}

// inProviderTx opens a provider-scoped transaction, resolves the caller's
// membership and runs fn.
func inProviderTx(ctx context.Context, db *repository.DB, c Caller, providerID string, access Access, now time.Time, fn func(ctx context.Context, tx pgx.Tx, m Member) error) error {
	if c.UserID == "" {
		return errs.New(errs.Unauthenticated)
	}
	if providerID == "" {
		return errs.New(errs.NotFound)
	}
	scope := repository.Scope{Kind: repository.ScopeProvider, UserID: c.UserID, ProviderID: providerID}
	err := db.InTx(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
		m, err := resolveMember(ctx, tx, c, providerID, access, now)
		if err != nil {
			return err
		}
		return fn(ctx, tx, m)
	})
	if errors.Is(err, errMFANeeded) {
		return mfaRequired(ctx, db, c.UserID)
	}
	return err
}

func (s *ProviderService) inProvider(ctx context.Context, c Caller, providerID string, access Access, fn func(ctx context.Context, tx pgx.Tx, m Member) error) error {
	return inProviderTx(ctx, s.d.DB, c, providerID, access, s.d.Clock.Now(), fn)
}

// mfaRequired builds 401 MFA_REQUIRED with details.enrolled, so the app opens
// AUTH-03 (set up) or AUTH-04 (enter a code).
func mfaRequired(ctx context.Context, db *repository.DB, userID string) error {
	var enrolled bool
	err := db.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		u, err := repository.Queries(tx).GetUserByID(ctx, userID)
		if err != nil {
			return err
		}
		enrolled = u.TotpEnrolledAt.Valid
		return nil
	})
	if err != nil {
		return err
	}
	return errs.New(errs.MFARequired).WithDetails(map[string]any{"enrolled": enrolled})
}

// limits reads the platform limits that bound provider choices.
func (s *ProviderService) limits(ctx context.Context) (provider.Limits, error) {
	ps, err := s.d.Settings.Get(ctx)
	if err != nil {
		return provider.Limits{}, err
	}
	return provider.Limits{
		MaxServiceMinutes:          ps.MaxServiceMinutes,
		MaxCancellationCutoffHours: ps.MaxCancellationCutoffHours,
		MaxDepositPercentBP:        ps.MaxDepositPercentBP,
		MaxRescheduleLimit:         ps.MaxRescheduleLimit,
		MaxFuturePerProvider:       ps.MaxFuturePerProvider,
	}, nil
}

// invalid turns collected problems into 400 VALIDATION_FAILED with
// details.fields and, for platform limits, details.limits (S04-AC4).
func invalid(p *provider.Problems) error {
	details := map[string]any{"fields": p.Fields}
	if len(p.Limits) > 0 {
		details["limits"] = p.Limits
	}
	return errs.New(errs.ValidationFailed).WithDetails(details)
}

func fieldError(field, msg string) error {
	return errs.New(errs.ValidationFailed).WithDetails(map[string]any{
		"fields": map[string]string{field: msg},
	})
}

// audit writes one audit_log row for a provider change inside tx.
func (s *ProviderService) audit(ctx context.Context, tx pgx.Tx, c Caller, m Member, action, targetType, targetID string, before, after map[string]any) error {
	_, err := s.d.Audit.Write(ctx, tx, repository.AuditEntry{
		ActorUserID: c.UserID,
		ActorRole:   m.Role,
		ProviderID:  m.ProviderID,
		Action:      action,
		TargetType:  targetType,
		TargetID:    targetID,
		Before:      before,
		After:       after,
		RequestID:   c.RequestID,
	})
	return err
}

// serviceAvailabilityChanged emits availability events for a service whose
// duration, buffers, options or staff changed: every eligible staff member's
// cache version moves, plus extraStaff (staff who just lost the service).
func (s *ProviderService) serviceAvailabilityChanged(ctx context.Context, tx pgx.Tx, providerID, serviceID string, extraStaff ...string) error {
	staff, err := repository.Queries(tx).ListEligibleStaffForService(ctx, sqlcgen.ListEligibleStaffForServiceParams{
		ProviderID: providerID, ServiceID: serviceID,
	})
	if err != nil {
		return err
	}
	return emitAvailabilityChanged(ctx, tx, s.d.Outbox, providerID, append(staff, extraStaff...), []string{serviceID})
}
