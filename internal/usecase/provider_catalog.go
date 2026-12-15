package usecase

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// MoneyView is an amount in minor units with its currency.
type MoneyView struct {
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
}

// OptionView is the TSP §4.16 Option.
type OptionView struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	ExtraMinutes int       `json:"extra_minutes"`
	ExtraPrice   MoneyView `json:"extra_price"`
}

// ServiceView is the TSP §4.16 Service, plus arrival_notes and the reasons a
// service is not bookable (PRV-22 "why not").
type ServiceView struct {
	ID                  string       `json:"id"`
	Name                string       `json:"name"`
	Description         *string      `json:"description"`
	ArrivalNotes        *string      `json:"arrival_notes"`
	DurationMinutes     int          `json:"duration_minutes"`
	BufferBeforeMinutes int          `json:"buffer_before_minutes"`
	BufferAfterMinutes  int          `json:"buffer_after_minutes"`
	Price               MoneyView    `json:"price"`
	Sensitive           bool         `json:"sensitive"`
	PolicyVersionID     *string      `json:"policy_version_id"`
	Options             []OptionView `json:"options"`
	EligibleStaffIDs    []string     `json:"eligible_staff_ids"`
	Bookable            bool         `json:"bookable"`
	NotBookableReasons  []string     `json:"not_bookable_reasons"`
	DeletedAt           *time.Time   `json:"deleted_at"`
}

// PolicyView is the TSP §4.16 PolicyVersion.
type PolicyView struct {
	ID                      string    `json:"id"`
	CancellationCutoffHours int       `json:"cancellation_cutoff_hours"`
	LateCancelConsequence   string    `json:"late_cancel_consequence"`
	RescheduleLimit         int       `json:"reschedule_limit"`
	DepositType             string    `json:"deposit_type"`
	DepositValue            int64     `json:"deposit_value"`
	CreatedBy               string    `json:"created_by"`
	CreatedAt               time.Time `json:"created_at"`
	InUseAsDefault          bool      `json:"in_use_as_default"`
	OverrideServiceIDs      []string  `json:"override_service_ids"`
}

// PoliciesPage is a keyset page of policy versions, newest first.
type PoliciesPage struct {
	Items      []PolicyView `json:"items"`
	NextCursor *string      `json:"next_cursor"`
}

// ServiceInput is a service create body or a PATCH (nil leaves a field as it is).
type ServiceInput struct {
	Name                *string
	DescriptionSet      bool
	Description         *string
	ArrivalNotesSet     bool
	ArrivalNotes        *string
	DurationMinutes     *int
	BufferBeforeMinutes *int
	BufferAfterMinutes  *int
	PriceMinor          *int64
	Sensitive           *bool
	PolicyVersionIDSet  bool
	PolicyVersionID     *string
}

// OptionInput is an option create body or a PATCH.
type OptionInput struct {
	Name            *string
	ExtraMinutes    *int
	ExtraPriceMinor *int64
}

// PolicyInput is the POST policies body.
type PolicyInput struct {
	CancellationCutoffHours int
	LateCancelConsequence   string
	RescheduleLimit         int
	DepositType             string
	DepositValue            int64
}

// ListServices lists services with options, eligibility and bookability
// (TSP §4.16). Staff-role callers see their own eligibility only.
func (s *ProviderService) ListServices(ctx context.Context, c Caller, providerID string, includeDeleted bool) ([]ServiceView, error) {
	var out []ServiceView
	err := s.inProvider(ctx, c, providerID, AnyMember, func(ctx context.Context, tx pgx.Tx, _ Member) error {
		var err error
		out, err = s.serviceViews(ctx, repository.Queries(tx), providerID, includeDeleted)
		return err
	})
	return out, err
}

// CreateService adds a service (owner only, PRV-23). Clinics default to
// sensitive (discreet notifications).
func (s *ProviderService) CreateService(ctx context.Context, c Caller, providerID string, in ServiceInput) (ServiceView, error) {
	var verr error
	lim, err := s.limits(ctx)
	if err != nil {
		return ServiceView{}, err
	}
	if in.Name == nil || in.DurationMinutes == nil || in.PriceMinor == nil {
		p := provider.NewProblems()
		if in.Name == nil {
			p.Add("name", "is required")
		}
		if in.DurationMinutes == nil {
			p.Add("duration_minutes", "is required")
		}
		if in.PriceMinor == nil {
			p.Add("price_minor", "is required")
		}
		verr = invalid(p)
	}
	now := s.d.Clock.Now()
	serviceID := id.New(id.Service)
	var out ServiceView
	err = s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, m Member) error {
		if verr != nil {
			return verr
		}
		q := repository.Queries(tx)
		prov, err := q.GetProvider(ctx, providerID)
		if err != nil {
			return err
		}
		next := sqlcgen.Service{Currency: "ETB", Sensitive: prov.Category == "clinic"}
		if err := s.applyService(ctx, q, providerID, prov.DefaultPolicyVersionID, &next, in, lim); err != nil {
			return err
		}
		if err := q.InsertService(ctx, sqlcgen.InsertServiceParams{
			ID:                  serviceID,
			ProviderID:          providerID,
			Name:                next.Name,
			Description:         next.Description,
			ArrivalNotes:        next.ArrivalNotes,
			DurationMinutes:     next.DurationMinutes,
			BufferBeforeMinutes: next.BufferBeforeMinutes,
			BufferAfterMinutes:  next.BufferAfterMinutes,
			PriceMinor:          next.PriceMinor,
			Currency:            next.Currency,
			Sensitive:           next.Sensitive,
			PolicyVersionID:     next.PolicyVersionID,
			Now:                 repository.Timestamptz(now),
		}); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, c, m, "service.created", "service", serviceID, nil, serviceAudit(next)); err != nil {
			return err
		}
		if err := s.serviceAvailabilityChanged(ctx, tx, providerID, serviceID); err != nil {
			return err
		}
		out, err = s.serviceView(ctx, q, providerID, serviceID)
		return err
	})
	return out, err
}

// UpdateService changes a service (owner only). Existing bookings keep their
// snapshot; the availability cache bump arrives with the cache in S05.
func (s *ProviderService) UpdateService(ctx context.Context, c Caller, providerID, serviceID string, in ServiceInput) (ServiceView, error) {
	lim, err := s.limits(ctx)
	if err != nil {
		return ServiceView{}, err
	}
	now := s.d.Clock.Now()
	var out ServiceView
	err = s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, m Member) error {
		q := repository.Queries(tx)
		prov, err := q.GetProvider(ctx, providerID)
		if err != nil {
			return err
		}
		cur, err := q.GetServiceForUpdate(ctx, sqlcgen.GetServiceForUpdateParams{ID: serviceID, ProviderID: providerID})
		if err != nil {
			if isNotFound(err) {
				return errs.New(errs.NotFound)
			}
			return err
		}
		next := cur
		if err := s.applyService(ctx, q, providerID, prov.DefaultPolicyVersionID, &next, in, lim); err != nil {
			return err
		}
		if err := q.UpdateService(ctx, sqlcgen.UpdateServiceParams{
			ID:                  serviceID,
			ProviderID:          providerID,
			Name:                next.Name,
			Description:         next.Description,
			ArrivalNotes:        next.ArrivalNotes,
			DurationMinutes:     next.DurationMinutes,
			BufferBeforeMinutes: next.BufferBeforeMinutes,
			BufferAfterMinutes:  next.BufferAfterMinutes,
			PriceMinor:          next.PriceMinor,
			Sensitive:           next.Sensitive,
			PolicyVersionID:     next.PolicyVersionID,
			Now:                 repository.Timestamptz(now),
		}); err != nil {
			return err
		}
		before, after := diffMaps(serviceAudit(cur), serviceAudit(next))
		if len(after) > 0 {
			if err := s.audit(ctx, tx, c, m, "service.updated", "service", serviceID, before, after); err != nil {
				return err
			}
			if err := s.serviceAvailabilityChanged(ctx, tx, providerID, serviceID); err != nil {
				return err
			}
		}
		out, err = s.serviceView(ctx, q, providerID, serviceID)
		return err
	})
	return out, err
}

// applyService validates in and applies it onto svc. defaultPolicy is the
// provider's default, used when the service has no override.
func (s *ProviderService) applyService(ctx context.Context, q *sqlcgen.Queries, providerID string, defaultPolicy pgtype.Text, svc *sqlcgen.Service, in ServiceInput, lim provider.Limits) error {
	p := provider.NewProblems()
	if in.Name != nil {
		svc.Name = strings.TrimSpace(*in.Name)
	}
	if in.DescriptionSet {
		v, ok := provider.OptionalText(in.Description, provider.MaxServiceDescription)
		if !ok {
			p.Add("description", "must be at most 500 characters")
		}
		svc.Description = textPtr(v)
	}
	if in.ArrivalNotesSet {
		v, ok := provider.OptionalText(in.ArrivalNotes, provider.MaxArrivalNotes)
		if !ok {
			p.Add("arrival_notes", "must be at most 300 characters")
		}
		svc.ArrivalNotes = textPtr(v)
	}
	if in.DurationMinutes != nil {
		svc.DurationMinutes = clampInt32(*in.DurationMinutes)
	}
	if in.BufferBeforeMinutes != nil {
		svc.BufferBeforeMinutes = clampInt32(*in.BufferBeforeMinutes)
	}
	if in.BufferAfterMinutes != nil {
		svc.BufferAfterMinutes = clampInt32(*in.BufferAfterMinutes)
	}
	if in.PriceMinor != nil {
		svc.PriceMinor = *in.PriceMinor
	}
	if in.Sensitive != nil {
		svc.Sensitive = *in.Sensitive
	}
	if in.PolicyVersionIDSet {
		svc.PolicyVersionID = textPtr(in.PolicyVersionID)
	}
	provider.ValidateService(provider.Service{
		Name:                svc.Name,
		DurationMinutes:     int(svc.DurationMinutes),
		BufferBeforeMinutes: int(svc.BufferBeforeMinutes),
		BufferAfterMinutes:  int(svc.BufferAfterMinutes),
		PriceMinor:          svc.PriceMinor,
	}, lim, p)
	if !p.Empty() {
		return invalid(p)
	}

	effective := defaultPolicy
	if svc.PolicyVersionID.Valid {
		effective = svc.PolicyVersionID
	}
	if !effective.Valid {
		return nil
	}
	pol, err := q.GetPolicyVersion(ctx, sqlcgen.GetPolicyVersionParams{ID: effective.String, ProviderID: providerID})
	if err != nil {
		if isNotFound(err) && svc.PolicyVersionID.Valid {
			return fieldError("policy_version_id", "is not a policy of this business")
		}
		return err
	}
	if provider.FixedDepositAbovePrice(policyOf(pol), svc.PriceMinor) {
		return fieldError("price_minor", "must not be below the fixed deposit of its policy")
	}
	return nil
}

// DeleteService soft-deletes a service; existing bookings keep their snapshot.
func (s *ProviderService) DeleteService(ctx context.Context, c Caller, providerID, serviceID string) error {
	now := s.d.Clock.Now()
	return s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, m Member) error {
		n, err := repository.Queries(tx).SoftDeleteService(ctx, sqlcgen.SoftDeleteServiceParams{
			ID: serviceID, ProviderID: providerID, Now: repository.Timestamptz(now),
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return errs.New(errs.NotFound)
		}
		if err := s.serviceAvailabilityChanged(ctx, tx, providerID, serviceID); err != nil {
			return err
		}
		return s.audit(ctx, tx, c, m, "service.deleted", "service", serviceID, nil, nil)
	})
}

// SetServiceStaff replaces the staff eligible for a service (owner only).
// This is the temporary direct write of S04-T08; S13-T04 replaces it with the
// set_service_eligibility schedule change and its impact preview.
func (s *ProviderService) SetServiceStaff(ctx context.Context, c Caller, providerID, serviceID string, staffIDs []string) (ServiceView, error) {
	want := slices.Clone(staffIDs)
	slices.Sort(want)
	want = slices.Compact(want)
	now := s.d.Clock.Now()
	var out ServiceView
	err := s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, m Member) error {
		q := repository.Queries(tx)
		if _, err := q.GetServiceForUpdate(ctx, sqlcgen.GetServiceForUpdateParams{ID: serviceID, ProviderID: providerID}); err != nil {
			if isNotFound(err) {
				return errs.New(errs.NotFound)
			}
			return err
		}
		live, err := q.ListLiveStaffIDs(ctx, providerID)
		if err != nil {
			return err
		}
		for _, sid := range want {
			if _, ok := slices.BinarySearch(live, sid); !ok {
				return fieldError("staff_ids", "must be staff calendars of this business")
			}
		}
		before, err := q.ListEligibleStaffForService(ctx, sqlcgen.ListEligibleStaffForServiceParams{ProviderID: providerID, ServiceID: serviceID})
		if err != nil {
			return err
		}
		// Staff rows are locked in ascending ID order, like schedule changes.
		if _, err := q.LockStaffRows(ctx, sqlcgen.LockStaffRowsParams{ProviderID: providerID, Ids: unionSorted(before, want)}); err != nil {
			return err
		}
		if err := q.DeleteStaffServicesForService(ctx, sqlcgen.DeleteStaffServicesForServiceParams{ProviderID: providerID, ServiceID: serviceID}); err != nil {
			return err
		}
		for _, sid := range want {
			if err := q.InsertStaffService(ctx, sqlcgen.InsertStaffServiceParams{
				ID:         repository.MustUUIDBytes(id.NewUUIDBytes()),
				ProviderID: providerID,
				StaffID:    sid,
				ServiceID:  serviceID,
				Now:        repository.Timestamptz(now),
			}); err != nil {
				return err
			}
		}
		if !slices.Equal(before, want) {
			if err := s.audit(ctx, tx, c, m, "service.eligibility_set", "service", serviceID,
				map[string]any{"staff_ids": before}, map[string]any{"staff_ids": want}); err != nil {
				return err
			}
			if err := s.serviceAvailabilityChanged(ctx, tx, providerID, serviceID, before...); err != nil {
				return err
			}
		}
		out, err = s.serviceView(ctx, q, providerID, serviceID)
		return err
	})
	return out, err
}

// CreateOption adds an option to a service (owner only).
func (s *ProviderService) CreateOption(ctx context.Context, c Caller, providerID, serviceID string, in OptionInput) (OptionView, error) {
	var verr error
	if in.Name == nil || in.ExtraMinutes == nil || in.ExtraPriceMinor == nil {
		p := provider.NewProblems()
		if in.Name == nil {
			p.Add("name", "is required")
		}
		if in.ExtraMinutes == nil {
			p.Add("extra_minutes", "is required")
		}
		if in.ExtraPriceMinor == nil {
			p.Add("extra_price_minor", "is required")
		}
		verr = invalid(p)
	}
	var opt provider.Option
	if verr == nil {
		opt = provider.Option{Name: strings.TrimSpace(*in.Name), ExtraMinutes: *in.ExtraMinutes, ExtraPriceMinor: *in.ExtraPriceMinor}
		p := provider.NewProblems()
		provider.ValidateOption(opt, p)
		if !p.Empty() {
			verr = invalid(p)
		}
	}
	now := s.d.Clock.Now()
	optionID := id.New(id.ServiceOption)
	err := s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, m Member) error {
		if verr != nil {
			return verr
		}
		q := repository.Queries(tx)
		if _, err := q.GetServiceForUpdate(ctx, sqlcgen.GetServiceForUpdateParams{ID: serviceID, ProviderID: providerID}); err != nil {
			if isNotFound(err) {
				return errs.New(errs.NotFound)
			}
			return err
		}
		if err := q.InsertServiceOption(ctx, sqlcgen.InsertServiceOptionParams{
			ID:              optionID,
			ProviderID:      providerID,
			ServiceID:       serviceID,
			Name:            opt.Name,
			ExtraMinutes:    clampInt32(opt.ExtraMinutes),
			ExtraPriceMinor: opt.ExtraPriceMinor,
			Now:             repository.Timestamptz(now),
		}); err != nil {
			return err
		}
		if err := s.serviceAvailabilityChanged(ctx, tx, providerID, serviceID); err != nil {
			return err
		}
		return s.audit(ctx, tx, c, m, "option.created", "service_option", optionID, nil, map[string]any{
			"service_id": serviceID, "name": opt.Name, "extra_minutes": opt.ExtraMinutes, "extra_price_minor": opt.ExtraPriceMinor,
		})
	})
	if err != nil {
		return OptionView{}, err
	}
	return OptionView{
		ID: optionID, Name: opt.Name, ExtraMinutes: opt.ExtraMinutes,
		ExtraPrice: MoneyView{AmountMinor: opt.ExtraPriceMinor, Currency: "ETB"},
	}, nil
}

// UpdateOption changes an option (owner only).
func (s *ProviderService) UpdateOption(ctx context.Context, c Caller, providerID, serviceID, optionID string, in OptionInput) (OptionView, error) {
	now := s.d.Clock.Now()
	var out OptionView
	err := s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, m Member) error {
		q := repository.Queries(tx)
		cur, err := q.GetServiceOptionForUpdate(ctx, sqlcgen.GetServiceOptionForUpdateParams{
			ID: optionID, ServiceID: serviceID, ProviderID: providerID,
		})
		if err != nil {
			if isNotFound(err) {
				return errs.New(errs.NotFound)
			}
			return err
		}
		opt := provider.Option{Name: cur.Name, ExtraMinutes: int(cur.ExtraMinutes), ExtraPriceMinor: cur.ExtraPriceMinor}
		if in.Name != nil {
			opt.Name = strings.TrimSpace(*in.Name)
		}
		if in.ExtraMinutes != nil {
			opt.ExtraMinutes = *in.ExtraMinutes
		}
		if in.ExtraPriceMinor != nil {
			opt.ExtraPriceMinor = *in.ExtraPriceMinor
		}
		p := provider.NewProblems()
		provider.ValidateOption(opt, p)
		if !p.Empty() {
			return invalid(p)
		}
		if err := q.UpdateServiceOption(ctx, sqlcgen.UpdateServiceOptionParams{
			ID:              optionID,
			ProviderID:      providerID,
			Name:            opt.Name,
			ExtraMinutes:    clampInt32(opt.ExtraMinutes),
			ExtraPriceMinor: opt.ExtraPriceMinor,
			Now:             repository.Timestamptz(now),
		}); err != nil {
			return err
		}
		before, after := diffMaps(
			map[string]any{"name": cur.Name, "extra_minutes": int(cur.ExtraMinutes), "extra_price_minor": cur.ExtraPriceMinor},
			map[string]any{"name": opt.Name, "extra_minutes": opt.ExtraMinutes, "extra_price_minor": opt.ExtraPriceMinor},
		)
		if len(after) > 0 {
			if err := s.audit(ctx, tx, c, m, "option.updated", "service_option", optionID, before, after); err != nil {
				return err
			}
			if err := s.serviceAvailabilityChanged(ctx, tx, providerID, serviceID); err != nil {
				return err
			}
		}
		out = OptionView{
			ID: optionID, Name: opt.Name, ExtraMinutes: opt.ExtraMinutes,
			ExtraPrice: MoneyView{AmountMinor: opt.ExtraPriceMinor, Currency: "ETB"},
		}
		return nil
	})
	return out, err
}

// DeleteOption soft-deletes an option (owner only).
func (s *ProviderService) DeleteOption(ctx context.Context, c Caller, providerID, serviceID, optionID string) error {
	now := s.d.Clock.Now()
	return s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, m Member) error {
		n, err := repository.Queries(tx).SoftDeleteServiceOption(ctx, sqlcgen.SoftDeleteServiceOptionParams{
			ID: optionID, ServiceID: serviceID, ProviderID: providerID, Now: repository.Timestamptz(now),
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return errs.New(errs.NotFound)
		}
		if err := s.serviceAvailabilityChanged(ctx, tx, providerID, serviceID); err != nil {
			return err
		}
		return s.audit(ctx, tx, c, m, "option.deleted", "service_option", optionID, nil, nil)
	})
}

type policyCursor struct {
	CreatedAt int64  `json:"c"`
	ID        string `json:"i"`
}

// ListPolicies pages through policy versions, newest first (owner only, PRV-24).
func (s *ProviderService) ListPolicies(ctx context.Context, c Caller, providerID, rawCursor string, limit int) (PoliciesPage, error) {
	var pos *policyCursor
	if rawCursor != "" {
		var pc policyCursor
		if err := s.d.Cursors.Decode(rawCursor, &pc); err != nil {
			return PoliciesPage{}, fieldError("cursor", "invalid or expired")
		}
		pos = &pc
	}
	out := PoliciesPage{Items: []PolicyView{}}
	err := s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, _ Member) error {
		q := repository.Queries(tx)
		lim := int32(limit + 1) // #nosec G115 -- limit is bounded <= 50
		var rows []sqlcgen.PolicyVersion
		var err error
		if pos == nil {
			rows, err = q.ListPolicyVersionsFirst(ctx, sqlcgen.ListPolicyVersionsFirstParams{ProviderID: providerID, Lim: lim})
		} else {
			rows, err = q.ListPolicyVersionsAfter(ctx, sqlcgen.ListPolicyVersionsAfterParams{
				ProviderID:      providerID,
				CursorCreatedAt: repository.Timestamptz(time.Unix(0, pos.CreatedAt)),
				CursorID:        pos.ID,
				Lim:             lim,
			})
		}
		if err != nil {
			return err
		}
		prov, err := q.GetProvider(ctx, providerID)
		if err != nil {
			return err
		}
		overrides, err := policyOverrides(ctx, q, providerID)
		if err != nil {
			return err
		}
		if len(rows) > limit {
			last := rows[limit-1]
			rows = rows[:limit]
			tok, err := s.d.Cursors.Encode(policyCursor{CreatedAt: last.CreatedAt.Time.UnixNano(), ID: last.ID})
			if err != nil {
				return err
			}
			out.NextCursor = &tok
		}
		for _, r := range rows {
			out.Items = append(out.Items, policyView(r, prov.DefaultPolicyVersionID, overrides))
		}
		return nil
	})
	return out, err
}

// CreatePolicy adds an immutable policy version (owner only, PRV-25).
// "Editing" a policy is creating a new version and pointing the default or a
// service override at it; changes apply to new bookings only.
func (s *ProviderService) CreatePolicy(ctx context.Context, c Caller, providerID string, in PolicyInput) (PolicyView, error) {
	var verr error
	lim, err := s.limits(ctx)
	if err != nil {
		return PolicyView{}, err
	}
	pol := provider.Policy{
		CancellationCutoffHours: in.CancellationCutoffHours,
		LateCancelConsequence:   in.LateCancelConsequence,
		RescheduleLimit:         in.RescheduleLimit,
		DepositType:             in.DepositType,
		DepositValue:            in.DepositValue,
	}
	p := provider.NewProblems()
	provider.ValidatePolicy(pol, lim, p)
	if !p.Empty() {
		verr = invalid(p)
	}
	now := s.d.Clock.Now()
	policyID := id.New(id.PolicyVersion)
	var out PolicyView
	err = s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, m Member) error {
		if verr != nil {
			return verr
		}
		q := repository.Queries(tx)
		if err := q.InsertPolicyVersion(ctx, sqlcgen.InsertPolicyVersionParams{
			ID:                      policyID,
			ProviderID:              providerID,
			CancellationCutoffHours: clampInt32(pol.CancellationCutoffHours),
			LateCancelConsequence:   pol.LateCancelConsequence,
			RescheduleLimit:         int16(pol.RescheduleLimit), // #nosec G115 -- validated <= platform limit
			DepositType:             pol.DepositType,
			DepositValue:            pol.DepositValue,
			CreatedByUserID:         c.UserID,
			Now:                     repository.Timestamptz(now),
		}); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, c, m, "policy.created", "policy_version", policyID, nil, map[string]any{
			"cancellation_cutoff_hours": pol.CancellationCutoffHours,
			"late_cancel_consequence":   pol.LateCancelConsequence,
			"reschedule_limit":          pol.RescheduleLimit,
			"deposit_type":              pol.DepositType,
			"deposit_value":             pol.DepositValue,
		}); err != nil {
			return err
		}
		row, err := q.GetPolicyVersion(ctx, sqlcgen.GetPolicyVersionParams{ID: policyID, ProviderID: providerID})
		if err != nil {
			return err
		}
		prov, err := q.GetProvider(ctx, providerID)
		if err != nil {
			return err
		}
		out = policyView(row, prov.DefaultPolicyVersionID, nil)
		return nil
	})
	return out, err
}

// SetDefaultPolicy points the provider's default at a policy version (owner
// only). A fixed deposit above the price of a service that uses the default
// is rejected (FR-080).
func (s *ProviderService) SetDefaultPolicy(ctx context.Context, c Caller, providerID, policyID string) (ProviderView, error) {
	now := s.d.Clock.Now()
	var out ProviderView
	err := s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, m Member) error {
		q := repository.Queries(tx)
		if _, err := q.LockProvider(ctx, providerID); err != nil {
			return err
		}
		pol, err := q.GetPolicyVersion(ctx, sqlcgen.GetPolicyVersionParams{ID: policyID, ProviderID: providerID})
		if err != nil {
			if isNotFound(err) {
				return fieldError("policy_version_id", "is not a policy of this business")
			}
			return err
		}
		services, err := q.ListServices(ctx, sqlcgen.ListServicesParams{ProviderID: providerID})
		if err != nil {
			return err
		}
		for _, svc := range services {
			if !svc.PolicyVersionID.Valid && provider.FixedDepositAbovePrice(policyOf(pol), svc.PriceMinor) {
				return fieldError("policy_version_id", "has a fixed deposit above the price of "+svc.Name)
			}
		}
		cur, err := loadProvider(ctx, q, providerID)
		if err != nil {
			return err
		}
		if err := q.SetProviderDefaultPolicy(ctx, sqlcgen.SetProviderDefaultPolicyParams{
			ID: providerID, PolicyVersionID: pgtype.Text{String: policyID, Valid: true}, Now: repository.Timestamptz(now),
		}); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, c, m, "policy.default_set", "provider", providerID,
			map[string]any{"default_policy_version_id": cur.DefaultPolicyVersionID},
			map[string]any{"default_policy_version_id": policyID}); err != nil {
			return err
		}
		// The default policy decides deposits, so the approval cutoff and
		// bookability of every service using it.
		if err := emitAvailabilityChanged(ctx, tx, s.d.Outbox, providerID, nil, nil); err != nil {
			return err
		}
		out, err = loadProvider(ctx, q, providerID)
		return err
	})
	return out, err
}

func (s *ProviderService) serviceView(ctx context.Context, q *sqlcgen.Queries, providerID, serviceID string) (ServiceView, error) {
	all, err := s.serviceViews(ctx, q, providerID, true)
	if err != nil {
		return ServiceView{}, err
	}
	for _, v := range all {
		if v.ID == serviceID {
			return v, nil
		}
	}
	return ServiceView{}, errs.New(errs.NotFound)
}

// serviceViews builds every service with its options, eligible staff and
// bookability in one pass over the provider's rows.
func (s *ProviderService) serviceViews(ctx context.Context, q *sqlcgen.Queries, providerID string, includeDeleted bool) ([]ServiceView, error) {
	prov, err := q.GetProvider(ctx, providerID)
	if err != nil {
		return nil, err
	}
	services, err := q.ListServices(ctx, sqlcgen.ListServicesParams{ProviderID: providerID, IncludeDeleted: includeDeleted})
	if err != nil {
		return nil, err
	}
	options, err := q.ListServiceOptions(ctx, providerID)
	if err != nil {
		return nil, err
	}
	links, err := q.ListStaffServiceIDs(ctx, providerID)
	if err != nil {
		return nil, err
	}
	policies := map[string]*provider.Policy{}
	policyFor := func(pid pgtype.Text) (*provider.Policy, error) {
		if !pid.Valid {
			return nil, nil
		}
		if p, ok := policies[pid.String]; ok {
			return p, nil
		}
		row, err := q.GetPolicyVersion(ctx, sqlcgen.GetPolicyVersionParams{ID: pid.String, ProviderID: providerID})
		if err != nil {
			return nil, err
		}
		pol := policyOf(row)
		policies[pid.String] = &pol
		return &pol, nil
	}

	optsBy := map[string][]OptionView{}
	for _, o := range options {
		optsBy[o.ServiceID] = append(optsBy[o.ServiceID], OptionView{
			ID: o.ID, Name: o.Name, ExtraMinutes: int(o.ExtraMinutes),
			ExtraPrice: MoneyView{AmountMinor: o.ExtraPriceMinor, Currency: "ETB"},
		})
	}
	staffBy := map[string][]string{}
	for _, l := range links {
		staffBy[l.ServiceID] = append(staffBy[l.ServiceID], l.StaffID)
	}

	out := make([]ServiceView, 0, len(services))
	for _, svc := range services {
		effective := prov.DefaultPolicyVersionID
		if svc.PolicyVersionID.Valid {
			effective = svc.PolicyVersionID
		}
		pol, err := policyFor(effective)
		if err != nil {
			return nil, err
		}
		reasons := provider.Bookability(provider.ServiceFacts{
			Deleted:             svc.DeletedAt.Valid,
			EligibleStaffCount:  len(staffBy[svc.ID]),
			EffectivePolicy:     pol,
			PaymentInstructions: prov.PaymentInstructions.Valid,
		})
		if reasons == nil {
			reasons = []string{}
		}
		opts := optsBy[svc.ID]
		if opts == nil {
			opts = []OptionView{}
		}
		staffIDs := staffBy[svc.ID]
		if staffIDs == nil {
			staffIDs = []string{}
		}
		out = append(out, ServiceView{
			ID:                  svc.ID,
			Name:                svc.Name,
			Description:         ptrText(svc.Description),
			ArrivalNotes:        ptrText(svc.ArrivalNotes),
			DurationMinutes:     int(svc.DurationMinutes),
			BufferBeforeMinutes: int(svc.BufferBeforeMinutes),
			BufferAfterMinutes:  int(svc.BufferAfterMinutes),
			Price:               MoneyView{AmountMinor: svc.PriceMinor, Currency: strings.TrimSpace(svc.Currency)},
			Sensitive:           svc.Sensitive,
			PolicyVersionID:     ptrText(svc.PolicyVersionID),
			Options:             opts,
			EligibleStaffIDs:    staffIDs,
			Bookable:            len(reasons) == 0,
			NotBookableReasons:  reasons,
			DeletedAt:           ptrTime(svc.DeletedAt),
		})
	}
	return out, nil
}

func policyOverrides(ctx context.Context, q *sqlcgen.Queries, providerID string) (map[string][]string, error) {
	rows, err := q.ListPolicyOverrides(ctx, providerID)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, r := range rows {
		out[r.PolicyVersionID.String] = append(out[r.PolicyVersionID.String], r.ID)
	}
	return out, nil
}

func policyView(r sqlcgen.PolicyVersion, defaultID pgtype.Text, overrides map[string][]string) PolicyView {
	ids := overrides[r.ID]
	if ids == nil {
		ids = []string{}
	}
	return PolicyView{
		ID:                      r.ID,
		CancellationCutoffHours: int(r.CancellationCutoffHours),
		LateCancelConsequence:   r.LateCancelConsequence,
		RescheduleLimit:         int(r.RescheduleLimit),
		DepositType:             r.DepositType,
		DepositValue:            r.DepositValue,
		CreatedBy:               r.CreatedByUserID,
		CreatedAt:               r.CreatedAt.Time.UTC(),
		InUseAsDefault:          defaultID.Valid && defaultID.String == r.ID,
		OverrideServiceIDs:      ids,
	}
}

func policyOf(r sqlcgen.PolicyVersion) provider.Policy {
	return provider.Policy{
		CancellationCutoffHours: int(r.CancellationCutoffHours),
		LateCancelConsequence:   r.LateCancelConsequence,
		RescheduleLimit:         int(r.RescheduleLimit),
		DepositType:             r.DepositType,
		DepositValue:            r.DepositValue,
	}
}

func serviceAudit(s sqlcgen.Service) map[string]any {
	return map[string]any{
		"name":                  s.Name,
		"description":           ptrText(s.Description),
		"arrival_notes":         ptrText(s.ArrivalNotes),
		"duration_minutes":      s.DurationMinutes,
		"buffer_before_minutes": s.BufferBeforeMinutes,
		"buffer_after_minutes":  s.BufferAfterMinutes,
		"price_minor":           s.PriceMinor,
		"sensitive":             s.Sensitive,
		"policy_version_id":     ptrText(s.PolicyVersionID),
	}
}

// diffMaps keeps only keys whose values differ. Pointer values compare by target.
func diffMaps(a, b map[string]any) (before, after map[string]any) {
	before, after = map[string]any{}, map[string]any{}
	for k, av := range a {
		bv := b[k]
		if !sameValue(av, bv) {
			before[k], after[k] = av, bv
		}
	}
	return before, after
}

func sameValue(a, b any) bool {
	if ap, ok := a.(*string); ok {
		bp, _ := b.(*string)
		return eqPtr(ap, bp)
	}
	return a == b
}

func unionSorted(a, b []string) []string {
	out := append(slices.Clone(a), b...)
	slices.Sort(out)
	return slices.Compact(out)
}

// clampInt32 narrows a validated int. Values outside int32 become the nearest
// bound, which every range check then rejects.
func clampInt32(v int) int32 {
	switch {
	case v > 1<<31-1:
		return 1<<31 - 1
	case v < -1<<31:
		return -1 << 31
	}
	return int32(v)
}
