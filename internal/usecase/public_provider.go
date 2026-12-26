package usecase

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// PublicProviderView is the TSP §4.4 ProviderPage.
type PublicProviderView struct {
	ID                  string              `json:"id"`
	Slug                string              `json:"slug"`
	Name                string              `json:"name"`
	Category            string              `json:"category"`
	Description         *string             `json:"description"`
	BusinessPhoneE164   string              `json:"business_phone_e164"`
	Location            LatLng              `json:"location"`
	Landmark            string              `json:"landmark"`
	SubCity             string              `json:"sub_city"`
	Woreda              *string             `json:"woreda"`
	TimeZone            string              `json:"time_zone"`
	BookingMode         string              `json:"booking_mode"`
	PaymentInstructions *string             `json:"payment_instructions"`
	RatingAverage       *float64            `json:"rating_average"`
	ReviewCount         int                 `json:"review_count"`
	ReliabilityBand     *string             `json:"reliability_band"`
	PhotoURL            *string             `json:"photo_url"`
	AcceptingBookings   bool                `json:"accepting_bookings"`
	Services            []PublicServiceView `json:"services"`
	Staff               []NamedView         `json:"staff"`
}

// PublicServiceView is the TSP §4.4 ServiceSummary.
type PublicServiceView struct {
	ID              string      `json:"id"`
	Name            string      `json:"name"`
	Description     *string     `json:"description"`
	DurationMinutes int         `json:"duration_minutes"`
	Price           MoneyView   `json:"price"`
	Deposit         DepositView `json:"deposit"`
	// PolicyVersionID is the policy in force: services share a visit only on
	// the same one.
	PolicyVersionID  string              `json:"policy_version_id"`
	Options          []BookingOptionView `json:"options"`
	EligibleStaffIDs []string            `json:"eligible_staff_ids"`
}

// DepositView is a policy's deposit rule: minor units when fixed, basis points
// when percent.
type DepositView struct {
	Type  string `json:"type"`
	Value int64  `json:"value"`
}

// GetPublicProvider returns a business's public page by slug. Services that
// cannot be booked are left out; a suspended business keeps its page with
// accepting_bookings = false.
func (s *AvailabilityService) GetPublicProvider(ctx context.Context, slug string) (PublicProviderView, error) {
	if !provider.ValidSlug(slug) {
		return PublicProviderView{}, errs.New(errs.NotFound)
	}
	var out PublicProviderView
	err := s.d.DB.InTx(ctx, repository.Scope{Kind: s.d.Scope}, func(ctx context.Context, tx pgx.Tx) error {
		q := repository.Queries(tx)
		p, err := q.GetPublicProvider(ctx, slug)
		if err != nil {
			return notFoundOr(err)
		}
		out = PublicProviderView{
			ID: p.ID, Slug: p.Slug, Name: p.Name, Category: p.Category,
			Description: nonEmpty(p.Description.String), BusinessPhoneE164: p.BusinessPhoneE164,
			Location: LatLng{Lat: p.Lat, Lng: p.Lng}, Landmark: p.Landmark, SubCity: p.SubCity,
			Woreda: nonEmpty(p.Woreda.String), TimeZone: p.TimeZone, BookingMode: p.BookingMode,
			PaymentInstructions: nonEmpty(p.PaymentInstructions.String), ReviewCount: int(p.ReviewCount),
			ReliabilityBand: nonEmpty(provider.ReliabilityBand(p.ReliabilityScore)), PhotoURL: photoURL(p.PhotoAttachmentID),
			AcceptingBookings: p.Status == "verified", Services: []PublicServiceView{}, Staff: []NamedView{},
		}
		if p.ReviewCount > 0 {
			avg := float64(p.RatingSum) / float64(p.ReviewCount)
			out.RatingAverage = &avg
		}
		if err := out.loadServices(ctx, q); err != nil {
			return err
		}
		staff, err := q.ListPublicStaff(ctx, p.ID)
		if err != nil {
			return err
		}
		for _, st := range staff {
			out.Staff = append(out.Staff, NamedView{ID: st.ID, DisplayName: st.DisplayName})
		}
		return nil
	})
	return out, err
}

func (v *PublicProviderView) loadServices(ctx context.Context, q *sqlcgen.Queries) error {
	services, err := q.ListPublicServices(ctx, v.ID)
	if err != nil {
		return err
	}
	options, err := q.ListPublicOptions(ctx, v.ID)
	if err != nil {
		return err
	}
	for _, svc := range services {
		if len(provider.Bookability(provider.ServiceFacts{
			EligibleStaffCount:  len(svc.EligibleStaffIds),
			EffectivePolicy:     &provider.Policy{DepositType: svc.DepositType, DepositValue: svc.DepositValue},
			PaymentInstructions: v.PaymentInstructions != nil,
		})) > 0 {
			continue
		}
		view := PublicServiceView{
			ID: svc.ID, Name: svc.Name, Description: nonEmpty(svc.Description.String),
			DurationMinutes: int(svc.DurationMinutes),
			Price:           MoneyView{AmountMinor: svc.PriceMinor, Currency: svc.Currency},
			Deposit:         DepositView{Type: svc.DepositType, Value: svc.DepositValue},
			PolicyVersionID: svc.PolicyVersionID,
			Options:         []BookingOptionView{}, EligibleStaffIDs: svc.EligibleStaffIds,
		}
		for _, o := range options {
			if o.ServiceID == svc.ID {
				view.Options = append(view.Options, BookingOptionView{
					ID: o.ID, Name: o.Name, ExtraMinutes: int(o.ExtraMinutes),
					ExtraPrice: MoneyView{AmountMinor: o.ExtraPriceMinor, Currency: svc.Currency},
				})
			}
		}
		v.Services = append(v.Services, view)
	}
	return nil
}
