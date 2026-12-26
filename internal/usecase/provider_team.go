package usecase

import (
	"context"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// InviteLifetime is how long a member invite link works (TSP §3.2).
const InviteLifetime = 7 * 24 * time.Hour

// MembershipProviderView is the provider summary on a membership.
type MembershipProviderView struct {
	ID     string `json:"id"`
	Slug   string `json:"slug"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

// MembershipView is the account's view of one membership (GET /v1/me/memberships).
type MembershipView struct {
	ID       string                 `json:"id"`
	Provider MembershipProviderView `json:"provider"`
	Role     string                 `json:"role"`
	StaffID  *string                `json:"staff_id"`
}

// MemberUserView is the member's account summary.
type MemberUserView struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

// MemberView is the TSP §4.12 Member.
type MemberView struct {
	MembershipID string         `json:"membership_id"`
	User         MemberUserView `json:"user"`
	Role         string         `json:"role"`
	StaffID      *string        `json:"staff_id"`
	CreatedAt    time.Time      `json:"created_at"`
}

// InviteCreatedView is returned once when an invite is created; the token is
// only in the URL and never stored.
type InviteCreatedView struct {
	InviteURL string    `json:"invite_url"`
	ExpiresAt time.Time `json:"expires_at"`
}

// InviteView is what PRV-29 shows before joining.
type InviteView struct {
	ProviderName     string    `json:"provider_name"`
	Role             string    `json:"role"`
	StaffDisplayName *string   `json:"staff_display_name"`
	ExpiresAt        time.Time `json:"expires_at"`
}

// StaffView is the TSP §4.13 Staff.
type StaffView struct {
	ID              string   `json:"id"`
	DisplayName     string   `json:"display_name"`
	ServiceIDs      []string `json:"service_ids"`
	MembershipID    *string  `json:"membership_id"`
	ScheduleVersion int64    `json:"schedule_version"`
}

// ListMyMemberships returns the caller's live memberships (GLB-01 provider switch).
func (s *ProviderService) ListMyMemberships(ctx context.Context, userID string) ([]MembershipView, error) {
	out := []MembershipView{}
	err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := repository.Queries(tx).ListMyMemberships(ctx, userID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			out = append(out, MembershipView{
				ID: r.ID,
				Provider: MembershipProviderView{
					ID: r.ProviderID, Slug: r.ProviderSlug, Name: r.ProviderName, Status: r.ProviderStatus,
				},
				Role:    r.Role,
				StaffID: ptrText(r.StaffID),
			})
		}
		return nil
	})
	return out, err
}

// ListMembers lists the live members of a provider (owner only, PRV-26).
func (s *ProviderService) ListMembers(ctx context.Context, c Caller, providerID string) ([]MemberView, error) {
	out := []MemberView{}
	err := s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, _ Member) error {
		rows, err := repository.Queries(tx).ListMembers(ctx, providerID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			out = append(out, MemberView{
				MembershipID: r.ID,
				User:         MemberUserView{ID: r.UserID, DisplayName: r.DisplayName},
				Role:         r.Role,
				StaffID:      ptrText(r.StaffID),
				CreatedAt:    r.CreatedAt.Time.UTC(),
			})
		}
		return nil
	})
	return out, err
}

// CreateInviteInput is the POST member-invites body.
type CreateInviteInput struct {
	Role    string
	StaffID *string
}

// CreateMemberInvite creates a 7-day invite link (owner only, PRV-28). The
// staff role needs a calendar; an owner may get one too (UQ-16 left open).
func (s *ProviderService) CreateMemberInvite(ctx context.Context, c Caller, providerID string, in CreateInviteInput) (InviteCreatedView, error) {
	var verr error
	p := provider.NewProblems()
	if !provider.ValidRole(in.Role) {
		p.Add("role", "must be owner, receptionist or staff")
	}
	staffID := ""
	if in.StaffID != nil {
		staffID = strings.TrimSpace(*in.StaffID)
	}
	if in.Role == provider.RoleStaff && staffID == "" {
		p.Add("staff_id", "is required for the staff role")
	}
	if in.Role == provider.RoleReceptionist && staffID != "" {
		p.Add("staff_id", "is not used for the receptionist role")
	}
	if !p.Empty() {
		verr = invalid(p)
	}
	token, hash, err := auth.GenerateOpaqueToken()
	if err != nil {
		return InviteCreatedView{}, err
	}
	now := s.d.Clock.Now()
	expires := now.Add(InviteLifetime)
	err = s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, m Member) error {
		if verr != nil {
			return verr
		}
		q := repository.Queries(tx)
		if staffID != "" {
			if _, err := q.GetStaff(ctx, sqlcgen.GetStaffParams{ID: staffID, ProviderID: providerID}); err != nil {
				if isNotFound(err) {
					return fieldError("staff_id", "is not a staff calendar of this business")
				}
				return err
			}
		}
		inviteID := id.NewUUIDBytes()
		if err := q.InsertMemberInvite(ctx, sqlcgen.InsertMemberInviteParams{
			ID:              repository.MustUUIDBytes(inviteID),
			ProviderID:      providerID,
			Role:            in.Role,
			StaffID:         repository.OptionalText(staffID),
			TokenHash:       hash,
			CreatedByUserID: c.UserID,
			ExpiresAt:       repository.Timestamptz(expires),
			Now:             repository.Timestamptz(now),
		}); err != nil {
			return err
		}
		after := map[string]any{"role": in.Role, "expires_at": expires}
		if staffID != "" {
			after["staff_id"] = staffID
		}
		return s.audit(ctx, tx, c, m, "member.invited", "member_invite", uuidString(inviteID), nil, after)
	})
	if err != nil {
		return InviteCreatedView{}, err
	}
	return InviteCreatedView{
		InviteURL: strings.TrimRight(s.d.WebBaseURL, "/") + "/invites/member/" + url.PathEscape(token),
		ExpiresAt: expires,
	}, nil
}

// resolveInvite maps a raw token to its invite. Wrong, expired and used
// tokens all return the same 404 (TSP §6.1).
func (s *ProviderService) resolveInvite(ctx context.Context, token string) (repository.MemberInviteRef, error) {
	if token == "" || len(token) > 128 {
		return repository.MemberInviteRef{}, errs.New(errs.NotFound)
	}
	var ref repository.MemberInviteRef
	err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopePublic}, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		ref, err = repository.LookupMemberInvite(ctx, tx, auth.HashToken(token))
		return err
	})
	if isNotFound(err) {
		return ref, errs.New(errs.NotFound)
	}
	return ref, err
}

// GetMemberInvite returns what PRV-29 shows: business, role and calendar.
func (s *ProviderService) GetMemberInvite(ctx context.Context, c Caller, token string) (InviteView, error) {
	ref, err := s.resolveInvite(ctx, token)
	if err != nil {
		return InviteView{}, err
	}
	now := s.d.Clock.Now()
	var out InviteView
	scope := repository.Scope{Kind: repository.ScopeProvider, UserID: c.UserID, ProviderID: ref.ProviderID}
	err = s.d.DB.InTx(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
		v, err := repository.Queries(tx).GetMemberInviteView(ctx, ref.InviteID)
		if err != nil {
			if isNotFound(err) {
				return errs.New(errs.NotFound)
			}
			return err
		}
		if v.AcceptedAt.Valid || !v.ExpiresAt.Time.After(now) {
			return errs.New(errs.NotFound)
		}
		out = InviteView{
			ProviderName:     v.ProviderName,
			Role:             v.Role,
			StaffDisplayName: ptrText(v.StaffDisplayName),
			ExpiresAt:        v.ExpiresAt.Time.UTC(),
		}
		return nil
	})
	return out, err
}

// AcceptMemberInvite joins the caller to the business (PRV-29). An existing
// live membership returns 409 ALREADY_MEMBER with the provider ID.
func (s *ProviderService) AcceptMemberInvite(ctx context.Context, c Caller, token string) (MembershipView, error) {
	ref, err := s.resolveInvite(ctx, token)
	if err != nil {
		return MembershipView{}, err
	}
	now := s.d.Clock.Now()
	alreadyMember := errs.New(errs.AlreadyMember).WithDetails(map[string]any{"provider_id": ref.ProviderID})
	var out MembershipView
	scope := repository.Scope{Kind: repository.ScopeProvider, UserID: c.UserID, ProviderID: ref.ProviderID}
	err = s.d.DB.InTx(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
		q := repository.Queries(tx)
		inv, err := q.GetMemberInviteForUpdate(ctx, ref.InviteID)
		if err != nil {
			if isNotFound(err) {
				return errs.New(errs.NotFound)
			}
			return err
		}
		if inv.AcceptedAt.Valid || !inv.ExpiresAt.Time.After(now) {
			return errs.New(errs.NotFound)
		}
		if _, err := q.GetLiveMembership(ctx, sqlcgen.GetLiveMembershipParams{ProviderID: ref.ProviderID, UserID: c.UserID}); err == nil {
			return alreadyMember
		} else if !isNotFound(err) {
			return err
		}
		if inv.StaffID.Valid {
			// The lock waits for a removal under way, which then shows.
			if _, err := q.LockStaffRows(ctx, sqlcgen.LockStaffRowsParams{ProviderID: ref.ProviderID, Ids: []string{inv.StaffID.String}}); err != nil {
				return err
			}
			if _, err := q.GetStaff(ctx, sqlcgen.GetStaffParams{ID: inv.StaffID.String, ProviderID: ref.ProviderID}); err != nil {
				if isNotFound(err) {
					return errs.New(errs.NotFound)
				}
				return err
			}
		}
		membershipID := id.New(id.Membership)
		if err := q.InsertMembership(ctx, sqlcgen.InsertMembershipParams{
			ID:         membershipID,
			ProviderID: ref.ProviderID,
			UserID:     c.UserID,
			Role:       inv.Role,
			StaffID:    inv.StaffID,
			Now:        repository.Timestamptz(now),
		}); err != nil {
			if _, ok := repository.IsKind(err, repository.KindUnique); ok {
				return alreadyMember
			}
			return err
		}
		if err := q.MarkMemberInviteAccepted(ctx, sqlcgen.MarkMemberInviteAcceptedParams{
			ID: ref.InviteID, Now: repository.Timestamptz(now),
		}); err != nil {
			return err
		}
		joined := Member{ID: membershipID, ProviderID: ref.ProviderID, UserID: c.UserID, Role: inv.Role, StaffID: inv.StaffID.String}
		if err := s.audit(ctx, tx, c, joined, "member.joined", "membership", membershipID, nil, map[string]any{
			"role": inv.Role, "staff_id": ptrText(inv.StaffID),
		}); err != nil {
			return err
		}
		p, err := q.GetProvider(ctx, ref.ProviderID)
		if err != nil {
			return err
		}
		out = MembershipView{
			ID:       membershipID,
			Provider: MembershipProviderView{ID: p.ID, Slug: p.Slug, Name: p.Name, Status: p.Status},
			Role:     inv.Role,
			StaffID:  ptrText(inv.StaffID),
		}
		return nil
	})
	return out, err
}

// RemoveMember ends a membership (owner only, PRV-42). The last owner cannot
// be removed. A staff member's calendar stays for a replacement. One with
// bookings ahead leaves through the remove_staff schedule change, which
// settles them (S13-T08).
func (s *ProviderService) RemoveMember(ctx context.Context, c Caller, providerID, membershipID string) error {
	now := s.d.Clock.Now()
	return s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, m Member) error {
		q := repository.Queries(tx)
		// The providers row serializes membership changes of one business.
		if _, err := q.LockProvider(ctx, providerID); err != nil {
			return err
		}
		target, err := q.GetMemberForUpdate(ctx, sqlcgen.GetMemberForUpdateParams{ID: membershipID, ProviderID: providerID})
		if err != nil {
			if isNotFound(err) {
				return errs.New(errs.NotFound)
			}
			return err
		}
		if target.Role == provider.RoleOwner {
			owners, err := q.LockLiveMembershipsByRole(ctx, sqlcgen.LockLiveMembershipsByRoleParams{
				ProviderID: providerID, Role: provider.RoleOwner,
			})
			if err != nil {
				return err
			}
			if len(owners) <= 1 {
				return errs.New(errs.LastOwner)
			}
		}
		if target.Role == provider.RoleStaff && target.StaffID.Valid {
			// New bookings wait for this lock; those already made are counted.
			if _, err := q.LockStaffRows(ctx, sqlcgen.LockStaffRowsParams{ProviderID: providerID, Ids: []string{target.StaffID.String}}); err != nil {
				return err
			}
			ahead, err := q.CountBookingsAhead(ctx, sqlcgen.CountBookingsAheadParams{
				ProviderID: providerID, StaffID: target.StaffID.String, Now: repository.Timestamptz(now),
			})
			if err != nil {
				return err
			}
			if ahead > 0 {
				return errs.New(errs.FutureBookingsExist)
			}
		}
		if err := q.RemoveMembership(ctx, sqlcgen.RemoveMembershipParams{
			ID: membershipID, ProviderID: providerID, Now: repository.Timestamptz(now),
		}); err != nil {
			return err
		}
		// The calendars stay, but feed links the member may still hold stop. An
		// owner can have made one for every calendar.
		if target.Role == provider.RoleOwner {
			if err := q.ClearProviderFeedKeys(ctx, sqlcgen.ClearProviderFeedKeysParams{
				ProviderID: providerID, Now: repository.Timestamptz(now),
			}); err != nil {
				return err
			}
		} else if target.StaffID.Valid {
			if _, err := q.SetStaffFeedKey(ctx, sqlcgen.SetStaffFeedKeyParams{
				ID: target.StaffID.String, ProviderID: providerID, Now: repository.Timestamptz(now),
			}); err != nil {
				return err
			}
		}
		return s.audit(ctx, tx, c, m, "member.removed", "membership", membershipID,
			map[string]any{"role": target.Role, "user_id": target.UserID, "staff_id": ptrText(target.StaffID)}, nil)
	})
}

// ListStaff lists staff calendars; the staff role sees only its own (TSP §4.13).
func (s *ProviderService) ListStaff(ctx context.Context, c Caller, providerID string) ([]StaffView, error) {
	var out []StaffView
	err := s.inProvider(ctx, c, providerID, AnyMember, func(ctx context.Context, tx pgx.Tx, _ Member) error {
		var err error
		out, err = s.staffViews(ctx, repository.Queries(tx), providerID)
		return err
	})
	return out, err
}

// CreateStaff adds a staff calendar (owner only).
func (s *ProviderService) CreateStaff(ctx context.Context, c Caller, providerID, displayName string) (StaffView, error) {
	var verr error
	name, ok := provider.Text(displayName, 1, provider.MaxStaffNameLength)
	if !ok {
		verr = fieldError("display_name", "must be 1 to 80 characters")
	}
	now := s.d.Clock.Now()
	staffID := id.New(id.Staff)
	err := s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, m Member) error {
		if verr != nil {
			return verr
		}
		if err := repository.Queries(tx).InsertStaff(ctx, sqlcgen.InsertStaffParams{
			ID: staffID, ProviderID: providerID, DisplayName: name, Now: repository.Timestamptz(now),
		}); err != nil {
			return err
		}
		return s.audit(ctx, tx, c, m, "staff.created", "staff", staffID, nil, map[string]any{"display_name": name})
	})
	if err != nil {
		return StaffView{}, err
	}
	return StaffView{ID: staffID, DisplayName: name, ServiceIDs: []string{}}, nil
}

// UpdateStaff renames a staff calendar (owner only).
func (s *ProviderService) UpdateStaff(ctx context.Context, c Caller, providerID, staffID, displayName string) (StaffView, error) {
	var verr error
	name, ok := provider.Text(displayName, 1, provider.MaxStaffNameLength)
	if !ok {
		verr = fieldError("display_name", "must be 1 to 80 characters")
	}
	now := s.d.Clock.Now()
	var out StaffView
	err := s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, m Member) error {
		if verr != nil {
			return verr
		}
		q := repository.Queries(tx)
		cur, err := q.GetStaff(ctx, sqlcgen.GetStaffParams{ID: staffID, ProviderID: providerID})
		if err != nil {
			if isNotFound(err) {
				return errs.New(errs.NotFound)
			}
			return err
		}
		if _, err := q.UpdateStaffName(ctx, sqlcgen.UpdateStaffNameParams{
			ID: staffID, ProviderID: providerID, DisplayName: name, Now: repository.Timestamptz(now),
		}); err != nil {
			return err
		}
		if cur.DisplayName != name {
			if err := s.audit(ctx, tx, c, m, "staff.updated", "staff", staffID,
				map[string]any{"display_name": cur.DisplayName}, map[string]any{"display_name": name}); err != nil {
				return err
			}
		}
		all, err := s.staffViews(ctx, q, providerID)
		if err != nil {
			return err
		}
		for _, v := range all {
			if v.ID == staffID {
				out = v
			}
		}
		return nil
	})
	return out, err
}

func (s *ProviderService) staffViews(ctx context.Context, q *sqlcgen.Queries, providerID string) ([]StaffView, error) {
	rows, err := q.ListStaff(ctx, providerID)
	if err != nil {
		return nil, err
	}
	links, err := q.ListStaffServiceIDs(ctx, providerID)
	if err != nil {
		return nil, err
	}
	byStaff := map[string][]string{}
	for _, l := range links {
		byStaff[l.StaffID] = append(byStaff[l.StaffID], l.ServiceID)
	}
	out := make([]StaffView, 0, len(rows))
	for _, r := range rows {
		ids := byStaff[r.ID]
		if ids == nil {
			ids = []string{}
		}
		out = append(out, StaffView{
			ID: r.ID, DisplayName: r.DisplayName, ServiceIDs: ids,
			MembershipID: ptrText(r.MembershipID), ScheduleVersion: r.ScheduleVersion,
		})
	}
	return out, nil
}

func uuidString(b [16]byte) string {
	return pgtype.UUID{Bytes: b, Valid: true}.String()
}
