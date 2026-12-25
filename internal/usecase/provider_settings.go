package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	domainauth "github.com/schedora/schedora/internal/domain/auth"
	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// LatLng is a map position.
type LatLng struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

// ProviderView is the TSP §4.12 Provider: every column except the counters,
// plus rating_average and accepting_bookings.
type ProviderView struct {
	ID                           string     `json:"id"`
	Slug                         string     `json:"slug"`
	Name                         string     `json:"name"`
	Category                     string     `json:"category"`
	Description                  *string    `json:"description"`
	BusinessPhoneE164            string     `json:"business_phone_e164"`
	Location                     LatLng     `json:"location"`
	Landmark                     string     `json:"landmark"`
	SubCity                      string     `json:"sub_city"`
	Woreda                       *string    `json:"woreda"`
	Region                       string     `json:"region"`
	TimeZone                     string     `json:"time_zone"`
	Status                       string     `json:"status"`
	BookingMode                  string     `json:"booking_mode"`
	ResponseWindowMinutes        int        `json:"response_window_minutes"`
	ApprovalCutoffMinutes        int        `json:"approval_cutoff_minutes"`
	DepositWindowMinutes         int        `json:"deposit_window_minutes"`
	MinNoticeMinutes             int        `json:"min_notice_minutes"`
	MaxAdvanceDays               int        `json:"max_advance_days"`
	GraceMinutes                 int        `json:"grace_minutes"`
	MaxFutureBookingsPerCustomer int        `json:"max_future_bookings_per_customer"`
	RequireVerifiedPhone         bool       `json:"require_verified_phone"`
	ClosedOnPublicHolidays       bool       `json:"closed_on_public_holidays"`
	PaymentInstructions          *string    `json:"payment_instructions"`
	BaselineNoShowRate           *float64   `json:"baseline_no_show_rate"`
	ScheduleVersion              int64      `json:"schedule_version"`
	DefaultPolicyVersionID       *string    `json:"default_policy_version_id"`
	ReliabilityScore             float64    `json:"reliability_score"`
	RatingAverage                *float64   `json:"rating_average"`
	PhotoURL                     *string    `json:"photo_url"`
	AcceptingBookings            bool       `json:"accepting_bookings"`
	SuspendedAt                  *time.Time `json:"suspended_at"`
	VerifiedAt                   *time.Time `json:"verified_at"`
	CreatedAt                    time.Time  `json:"created_at"`
	UpdatedAt                    time.Time  `json:"updated_at"`
}

// CreateProviderInput is the POST /v1/providers body.
type CreateProviderInput struct {
	Name              string
	Slug              string
	Category          string
	BusinessPhoneE164 string
	Location          LatLng
	Landmark          string
	SubCity           string
	Woreda            *string
	Region            string
}

// CreateProvider registers a business with status applied; the caller becomes
// its owner (TSP §4.12, PRV-01).
func (s *ProviderService) CreateProvider(ctx context.Context, c Caller, in CreateProviderInput) (ProviderView, error) {
	p := provider.NewProblems()
	name, ok := provider.Text(in.Name, 1, provider.MaxNameLength)
	if !ok {
		p.Add("name", "must be 1 to 100 characters")
	}
	if !provider.ValidSlug(in.Slug) {
		p.Add("slug", "must be 3 to 40 lowercase letters, digits and hyphens")
	}
	if !provider.ValidCategory(in.Category) {
		p.Add("category", "must be salon, barber, clinic, tutor, spa or other")
	}
	phone, ok := domainauth.NormalizePhoneE164(in.BusinessPhoneE164)
	if !ok {
		p.Add("business_phone_e164", "must be a valid phone number")
	}
	if !provider.ValidLocation(in.Location.Lat, in.Location.Lng) {
		p.Add("location", "must be a map position")
	}
	landmark, ok := provider.Text(in.Landmark, 1, provider.MaxLandmarkLength)
	if !ok {
		p.Add("landmark", "must be 1 to 200 characters")
	}
	subCity, ok := provider.Text(in.SubCity, 1, provider.MaxSubCityLength)
	if !ok {
		p.Add("sub_city", "must be 1 to 80 characters")
	}
	woreda, ok := provider.OptionalText(in.Woreda, provider.MaxWoredaLength)
	if !ok {
		p.Add("woreda", "must be at most 40 characters")
	}
	region, ok := provider.Text(in.Region, 1, provider.MaxRegionLength)
	if !ok {
		p.Add("region", "must be 1 to 80 characters")
	}
	if !p.Empty() {
		return ProviderView{}, invalid(p)
	}

	now := s.d.Clock.Now()
	providerID := id.New(id.Provider)
	var out ProviderView
	scope := repository.Scope{Kind: repository.ScopeProvider, UserID: c.UserID, ProviderID: providerID}
	err := s.d.DB.InTx(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
		q := repository.Queries(tx)
		if err := q.InsertProvider(ctx, sqlcgen.InsertProviderParams{
			ID:                providerID,
			Slug:              in.Slug,
			Name:              name,
			Category:          in.Category,
			BusinessPhoneE164: phone,
			Lng:               in.Location.Lng,
			Lat:               in.Location.Lat,
			Landmark:          landmark,
			SubCity:           subCity,
			Woreda:            textPtr(woreda),
			Region:            region,
			Now:               repository.Timestamptz(now),
		}); err != nil {
			if c, ok := repository.IsKind(err, repository.KindUnique); ok && c == "providers_slug_unique" {
				return errs.New(errs.SlugTaken).WithDetails(map[string]any{
					"fields": map[string]string{"slug": "is taken"},
				})
			}
			return err
		}
		membershipID := id.New(id.Membership)
		if err := q.InsertMembership(ctx, sqlcgen.InsertMembershipParams{
			ID:         membershipID,
			ProviderID: providerID,
			UserID:     c.UserID,
			Role:       provider.RoleOwner,
			Now:        repository.Timestamptz(now),
		}); err != nil {
			return err
		}
		owner := Member{ID: membershipID, ProviderID: providerID, UserID: c.UserID, Role: provider.RoleOwner}
		if err := s.audit(ctx, tx, c, owner, "provider.created", "provider", providerID, nil, map[string]any{
			"slug": in.Slug, "name": name, "category": in.Category, "region": region,
		}); err != nil {
			return err
		}
		var err error
		out, err = loadProvider(ctx, q, providerID)
		return err
	})
	return out, err
}

// GetProvider returns the full settings to any member (TSP §4.12).
func (s *ProviderService) GetProvider(ctx context.Context, c Caller, providerID string) (ProviderView, error) {
	var out ProviderView
	err := s.inProvider(ctx, c, providerID, AnyMember, func(ctx context.Context, tx pgx.Tx, _ Member) error {
		var err error
		out, err = loadProvider(ctx, repository.Queries(tx), providerID)
		return err
	})
	return out, err
}

// UpdateProviderInput is a PATCH: nil leaves a field unchanged. The *Set
// flags tell an explicit null (clear) apart from an absent field.
type UpdateProviderInput struct {
	Name                         *string
	Category                     *string
	DescriptionSet               bool
	Description                  *string
	BusinessPhoneE164            *string
	Location                     *LatLng
	Landmark                     *string
	SubCity                      *string
	WoredaSet                    bool
	Woreda                       *string
	PaymentInstructionsSet       bool
	PaymentInstructions          *string
	BookingMode                  *string
	ResponseWindowMinutes        *int
	ApprovalCutoffMinutes        *int
	DepositWindowMinutes         *int
	MinNoticeMinutes             *int
	MaxAdvanceDays               *int
	GraceMinutes                 *int
	MaxFutureBookingsPerCustomer *int
	RequireVerifiedPhone         *bool
}

// UpdateProvider changes profile and booking rules (owner only). Region and
// closed_on_public_holidays are not patchable (TSP §4.12). A new name or place
// reaches every booking ahead (S13-T09).
func (s *ProviderService) UpdateProvider(ctx context.Context, c Caller, providerID string, in UpdateProviderInput) (ProviderView, error) {
	lim, err := s.limits(ctx)
	if err != nil {
		return ProviderView{}, err
	}
	var out ProviderView
	err = s.inProvider(ctx, c, providerID, OwnerOnly, func(ctx context.Context, tx pgx.Tx, m Member) error {
		q := repository.Queries(tx)
		if _, err := q.LockProvider(ctx, providerID); err != nil {
			return err
		}
		cur, err := loadProvider(ctx, q, providerID)
		if err != nil {
			return err
		}
		next, p := applyProviderPatch(cur, in)
		provider.ValidateSettings(settingsOf(next), lim, s.d.VerifiedPhoneAvailable, p)
		if !p.Empty() {
			return invalid(p)
		}
		if err := q.UpdateProviderSettings(ctx, sqlcgen.UpdateProviderSettingsParams{
			ID:                           providerID,
			Name:                         next.Name,
			Category:                     next.Category,
			Description:                  textPtr(next.Description),
			BusinessPhoneE164:            next.BusinessPhoneE164,
			Lng:                          next.Location.Lng,
			Lat:                          next.Location.Lat,
			Landmark:                     next.Landmark,
			SubCity:                      next.SubCity,
			Woreda:                       textPtr(next.Woreda),
			PaymentInstructions:          textPtr(next.PaymentInstructions),
			BookingMode:                  next.BookingMode,
			ResponseWindowMinutes:        int32(next.ResponseWindowMinutes),        // #nosec G115 -- validated range
			ApprovalCutoffMinutes:        int32(next.ApprovalCutoffMinutes),        // #nosec G115 -- validated range
			DepositWindowMinutes:         int32(next.DepositWindowMinutes),         // #nosec G115 -- validated range
			MinNoticeMinutes:             int32(next.MinNoticeMinutes),             // #nosec G115 -- validated range
			MaxAdvanceDays:               int32(next.MaxAdvanceDays),               // #nosec G115 -- validated range
			GraceMinutes:                 int32(next.GraceMinutes),                 // #nosec G115 -- validated range
			MaxFutureBookingsPerCustomer: int32(next.MaxFutureBookingsPerCustomer), // #nosec G115 -- validated range
			RequireVerifiedPhone:         next.RequireVerifiedPhone,
			Now:                          repository.Timestamptz(s.d.Clock.Now()),
		}); err != nil {
			return err
		}
		if err := s.rewritePlaces(ctx, tx, c, m, cur, next); err != nil {
			return err
		}
		before, after := providerDiff(cur, next)
		if len(after) > 0 {
			if err := s.audit(ctx, tx, c, m, "provider.updated", "provider", providerID, before, after); err != nil {
				return err
			}
			// Booking rules and payment instructions move every service's
			// next open slot; cached slots do not depend on them.
			if err := emitAvailabilityChanged(ctx, tx, s.d.Outbox, providerID, nil, nil); err != nil {
				return err
			}
		}
		out, err = loadProvider(ctx, q, providerID)
		return err
	})
	return out, err
}

// rewritePlaces brings the name and place in bookings ahead up to date. When
// the business moves, customers are told and may cancel for free; a new position
// on the map is a move, corrected directions are not. The caller holds the providers row, so no booking appears meanwhile.
func (s *ProviderService) rewritePlaces(ctx context.Context, tx pgx.Tx, c Caller, m Member, cur, next ProviderView) error {
	was, is := placeOf(cur), placeOf(next)
	moved := cur.Location != next.Location
	if maps.Equal(was, is) && cur.Name == next.Name {
		return nil
	}
	q := repository.Queries(tx)
	now := s.d.Clock.Now()
	ids, err := q.LockFutureBookings(ctx, sqlcgen.LockFutureBookingsParams{ProviderID: m.ProviderID, Now: repository.Timestamptz(now)})
	if err != nil {
		return fmt.Errorf("lock bookings ahead: %w", err)
	}
	place := maps.Clone(is)
	place["provider_name"] = next.Name
	encoded, err := json.Marshal(place)
	if err != nil {
		return fmt.Errorf("encode place: %w", err)
	}
	rows, err := q.RewriteBookingPlaces(ctx, sqlcgen.RewriteBookingPlacesParams{Place: encoded, Moved: moved, Now: repository.Timestamptz(now), Ids: ids})
	if err != nil {
		return fmt.Errorf("rewrite bookings ahead: %w", err)
	}
	if !moved {
		return nil
	}
	for _, r := range rows {
		if err := writeHistory(ctx, q, historyEntry{
			bookingID: r.ID, providerID: m.ProviderID, actorUserID: c.UserID, actorRole: m.Role,
			action: "relocated", before: was, after: is, requestID: c.RequestID,
		}, now); err != nil {
			return err
		}
		if err := emitBooking(ctx, tx, s.d.Outbox, EventBookingRelocated, r.ID, m.ProviderID, booking.Status(r.Status), r.Version); err != nil {
			return err
		}
	}
	return nil
}

// placeOf is the part of bookings.operational that says where a business is.
func placeOf(p ProviderView) map[string]any {
	place := map[string]any{"lat": p.Location.Lat, "lng": p.Location.Lng, "landmark": p.Landmark, "sub_city": p.SubCity}
	if p.Woreda != nil {
		place["woreda"] = *p.Woreda
	}
	return place
}

// applyProviderPatch validates the profile fields of in and applies every
// field onto cur. Settings ranges are checked by the caller on the result.
func applyProviderPatch(cur ProviderView, in UpdateProviderInput) (ProviderView, *provider.Problems) {
	p := provider.NewProblems()
	next := cur
	if in.Name != nil {
		if v, ok := provider.Text(*in.Name, 1, provider.MaxNameLength); ok {
			next.Name = v
		} else {
			p.Add("name", "must be 1 to 100 characters")
		}
	}
	if in.Category != nil {
		if provider.ValidCategory(*in.Category) {
			next.Category = *in.Category
		} else {
			p.Add("category", "must be salon, barber, clinic, tutor, spa or other")
		}
	}
	if in.DescriptionSet {
		if v, ok := provider.OptionalText(in.Description, provider.MaxDescriptionLength); ok {
			next.Description = v
		} else {
			p.Add("description", "must be at most 1000 characters")
		}
	}
	if in.BusinessPhoneE164 != nil {
		if v, ok := domainauth.NormalizePhoneE164(*in.BusinessPhoneE164); ok {
			next.BusinessPhoneE164 = v
		} else {
			p.Add("business_phone_e164", "must be a valid phone number")
		}
	}
	if in.Location != nil {
		if provider.ValidLocation(in.Location.Lat, in.Location.Lng) {
			next.Location = *in.Location
		} else {
			p.Add("location", "must be a map position")
		}
	}
	if in.Landmark != nil {
		if v, ok := provider.Text(*in.Landmark, 1, provider.MaxLandmarkLength); ok {
			next.Landmark = v
		} else {
			p.Add("landmark", "must be 1 to 200 characters")
		}
	}
	if in.SubCity != nil {
		if v, ok := provider.Text(*in.SubCity, 1, provider.MaxSubCityLength); ok {
			next.SubCity = v
		} else {
			p.Add("sub_city", "must be 1 to 80 characters")
		}
	}
	if in.WoredaSet {
		if v, ok := provider.OptionalText(in.Woreda, provider.MaxWoredaLength); ok {
			next.Woreda = v
		} else {
			p.Add("woreda", "must be at most 40 characters")
		}
	}
	if in.PaymentInstructionsSet {
		if v, ok := provider.OptionalText(in.PaymentInstructions, provider.MaxPaymentInstructions); ok {
			next.PaymentInstructions = v
		} else {
			p.Add("payment_instructions", "must be at most 500 characters")
		}
	}
	setString(&next.BookingMode, in.BookingMode)
	setInt(&next.ResponseWindowMinutes, in.ResponseWindowMinutes)
	setInt(&next.ApprovalCutoffMinutes, in.ApprovalCutoffMinutes)
	setInt(&next.DepositWindowMinutes, in.DepositWindowMinutes)
	setInt(&next.MinNoticeMinutes, in.MinNoticeMinutes)
	setInt(&next.MaxAdvanceDays, in.MaxAdvanceDays)
	setInt(&next.GraceMinutes, in.GraceMinutes)
	setInt(&next.MaxFutureBookingsPerCustomer, in.MaxFutureBookingsPerCustomer)
	if in.RequireVerifiedPhone != nil {
		next.RequireVerifiedPhone = *in.RequireVerifiedPhone
	}
	return next, p
}

func settingsOf(v ProviderView) provider.Settings {
	return provider.Settings{
		BookingMode:                  v.BookingMode,
		ResponseWindowMinutes:        v.ResponseWindowMinutes,
		ApprovalCutoffMinutes:        v.ApprovalCutoffMinutes,
		DepositWindowMinutes:         v.DepositWindowMinutes,
		MinNoticeMinutes:             v.MinNoticeMinutes,
		MaxAdvanceDays:               v.MaxAdvanceDays,
		GraceMinutes:                 v.GraceMinutes,
		MaxFutureBookingsPerCustomer: v.MaxFutureBookingsPerCustomer,
		RequireVerifiedPhone:         v.RequireVerifiedPhone,
	}
}

// providerDiff lists changed fields for the audit log (phones are masked by
// the audit writer).
func providerDiff(a, b ProviderView) (before, after map[string]any) {
	before, after = map[string]any{}, map[string]any{}
	add := func(k string, x, y any, changed bool) {
		if changed {
			before[k], after[k] = x, y
		}
	}
	add("name", a.Name, b.Name, a.Name != b.Name)
	add("category", a.Category, b.Category, a.Category != b.Category)
	add("description", a.Description, b.Description, !eqPtr(a.Description, b.Description))
	add("business_phone_e164", a.BusinessPhoneE164, b.BusinessPhoneE164, a.BusinessPhoneE164 != b.BusinessPhoneE164)
	add("location", a.Location, b.Location, a.Location != b.Location)
	add("landmark", a.Landmark, b.Landmark, a.Landmark != b.Landmark)
	add("sub_city", a.SubCity, b.SubCity, a.SubCity != b.SubCity)
	add("woreda", a.Woreda, b.Woreda, !eqPtr(a.Woreda, b.Woreda))
	add("payment_instructions", a.PaymentInstructions, b.PaymentInstructions, !eqPtr(a.PaymentInstructions, b.PaymentInstructions))
	add("booking_mode", a.BookingMode, b.BookingMode, a.BookingMode != b.BookingMode)
	add("response_window_minutes", a.ResponseWindowMinutes, b.ResponseWindowMinutes, a.ResponseWindowMinutes != b.ResponseWindowMinutes)
	add("approval_cutoff_minutes", a.ApprovalCutoffMinutes, b.ApprovalCutoffMinutes, a.ApprovalCutoffMinutes != b.ApprovalCutoffMinutes)
	add("deposit_window_minutes", a.DepositWindowMinutes, b.DepositWindowMinutes, a.DepositWindowMinutes != b.DepositWindowMinutes)
	add("min_notice_minutes", a.MinNoticeMinutes, b.MinNoticeMinutes, a.MinNoticeMinutes != b.MinNoticeMinutes)
	add("max_advance_days", a.MaxAdvanceDays, b.MaxAdvanceDays, a.MaxAdvanceDays != b.MaxAdvanceDays)
	add("grace_minutes", a.GraceMinutes, b.GraceMinutes, a.GraceMinutes != b.GraceMinutes)
	add("max_future_bookings_per_customer", a.MaxFutureBookingsPerCustomer, b.MaxFutureBookingsPerCustomer, a.MaxFutureBookingsPerCustomer != b.MaxFutureBookingsPerCustomer)
	add("require_verified_phone", a.RequireVerifiedPhone, b.RequireVerifiedPhone, a.RequireVerifiedPhone != b.RequireVerifiedPhone)
	return before, after
}

func loadProvider(ctx context.Context, q *sqlcgen.Queries, providerID string) (ProviderView, error) {
	r, err := q.GetProvider(ctx, providerID)
	if err != nil {
		if isNotFound(err) {
			return ProviderView{}, errs.New(errs.NotFound)
		}
		return ProviderView{}, err
	}
	v := ProviderView{
		ID:                           r.ID,
		Slug:                         r.Slug,
		Name:                         r.Name,
		Category:                     r.Category,
		Description:                  ptrText(r.Description),
		BusinessPhoneE164:            r.BusinessPhoneE164,
		Location:                     LatLng{Lat: r.Lat, Lng: r.Lng},
		Landmark:                     r.Landmark,
		SubCity:                      r.SubCity,
		Woreda:                       ptrText(r.Woreda),
		Region:                       r.Region,
		TimeZone:                     r.TimeZone,
		Status:                       r.Status,
		BookingMode:                  r.BookingMode,
		ResponseWindowMinutes:        int(r.ResponseWindowMinutes),
		ApprovalCutoffMinutes:        int(r.ApprovalCutoffMinutes),
		DepositWindowMinutes:         int(r.DepositWindowMinutes),
		MinNoticeMinutes:             int(r.MinNoticeMinutes),
		MaxAdvanceDays:               int(r.MaxAdvanceDays),
		GraceMinutes:                 int(r.GraceMinutes),
		MaxFutureBookingsPerCustomer: int(r.MaxFutureBookingsPerCustomer),
		RequireVerifiedPhone:         r.RequireVerifiedPhone,
		ClosedOnPublicHolidays:       r.ClosedOnPublicHolidays,
		PaymentInstructions:          ptrText(r.PaymentInstructions),
		BaselineNoShowRate:           ptrNumeric(r.BaselineNoShowRate),
		ScheduleVersion:              r.ScheduleVersion,
		DefaultPolicyVersionID:       ptrText(r.DefaultPolicyVersionID),
		ReliabilityScore:             r.ReliabilityScore,
		PhotoURL:                     photoURL(r.PhotoAttachmentID),
		SuspendedAt:                  ptrTime(r.SuspendedAt),
		VerifiedAt:                   ptrTime(r.VerifiedAt),
		CreatedAt:                    r.CreatedAt.Time.UTC(),
		UpdatedAt:                    r.UpdatedAt.Time.UTC(),
	}
	if r.ReviewCount > 0 {
		avg := float64(r.RatingSum) / float64(r.ReviewCount)
		v.RatingAverage = &avg
	}
	// A verified business with a default policy takes bookings; per-service
	// bookability is reported on each service.
	v.AcceptingBookings = r.Status == "verified" && r.DefaultPolicyVersionID.Valid
	return v, nil
}

func textPtr(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *s, Valid: true}
}

func ptrText(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	v := t.String
	return &v
}

func ptrTime(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

func ptrNumeric(n pgtype.Numeric) *float64 {
	if !n.Valid {
		return nil
	}
	f, err := n.Float64Value()
	if err != nil || !f.Valid {
		return nil
	}
	v := f.Float64
	return &v
}

func eqPtr[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func setString(dst *string, v *string) {
	if v != nil {
		*dst = *v
	}
}

func setInt(dst *int, v *int) {
	if v != nil {
		*dst = *v
	}
}
