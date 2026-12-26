// Package provider holds the pure rules for provider setup: field validation,
// settings ranges, policy limits and service bookability (TSP §4.12, §4.16,
// FR-080, FR-081).
package provider

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Categories of TSP §3.2 providers.category.
var Categories = []string{"salon", "barber", "clinic", "tutor", "spa", "other"}

// Currency prices every new service.
const Currency = "USD"

// Provider roles of TSP §6.1.
const (
	RoleOwner        = "owner"
	RoleReceptionist = "receptionist"
	RoleStaff        = "staff"
)

// Booking modes.
const (
	BookingModeInstant  = "instant"
	BookingModeApproval = "approval"
)

// Late cancellation consequences.
const (
	ConsequenceNone             = "none"
	ConsequenceDepositForfeited = "deposit_forfeited"
	ConsequenceStrike           = "strike"
)

// Late-cancellation consequences.
var LateConsequences = []string{ConsequenceNone, ConsequenceDepositForfeited, ConsequenceStrike}

// What counts against a business, and by how much (TSP §3.2 reliability_events).
const (
	ReliabilityNoShow       = "provider_no_show"
	ReliabilityCancellation = "provider_cancellation"
	ReliabilityStaleRefund  = "stale_refund"
)

// ReliabilityWeights are the points each event costs.
var ReliabilityWeights = map[string]int32{ReliabilityNoShow: 10, ReliabilityCancellation: 3, ReliabilityStaleRefund: 2}

// ReliabilityWindow is how long an event counts.
const ReliabilityWindow = 90 * 24 * time.Hour

// Reliability bands shown to customers (TSP §5.11).
const (
	BandReliable        = "reliable"
	BandUsuallyReliable = "usually_reliable"
)

// ReliabilityBand names the badge of a score; empty means no badge.
func ReliabilityBand(score float64) string {
	switch {
	case score >= 90:
		return BandReliable
	case score >= 70:
		return BandUsuallyReliable
	default:
		return ""
	}
}

// Deposit types.
const (
	DepositNone    = "none"
	DepositFixed   = "fixed"
	DepositPercent = "percent"
)

// Hard ranges that do not come from platform_settings (TSP §3.2). The
// platform-limited ones are in Limits.
const (
	MinSlugLength            = 3
	MaxSlugLength            = 40
	MaxNameLength            = 100
	MaxDescriptionLength     = 1000
	MaxLandmarkLength        = 200
	MaxSubCityLength         = 80
	MaxWoredaLength          = 40
	MaxRegionLength          = 80
	MaxPaymentInstructions   = 500
	MaxStaffNameLength       = 80
	MaxServiceNameLength     = 80
	MaxServiceDescription    = 500
	MaxArrivalNotes          = 300
	MaxBufferMinutes         = 120
	MaxOptionMinutes         = 240
	MaxOptionNameLength      = 80
	MinResponseWindowMinutes = 15
	MaxResponseWindowMinutes = 1440
	MinApprovalCutoffMinutes = 15
	MaxApprovalCutoffMinutes = 720
	MinDepositWindowMinutes  = 30
	MaxDepositWindowMinutes  = 1440
	MaxMinNoticeMinutes      = 10080
	MinMaxAdvanceDays        = 1
	MaxMaxAdvanceDays        = 365
	MinGraceMinutes          = 5
	MaxGraceMinutes          = 60
	// BasisPointsWhole is 100 %.
	BasisPointsWhole = 10000
)

// Limits are the platform_settings values that bound provider choices.
type Limits struct {
	MaxServiceMinutes          int
	MaxCancellationCutoffHours int
	MaxDepositPercentBP        int
	MaxRescheduleLimit         int
	MaxFuturePerProvider       int
}

// Problems collects validation failures: a message per field and, for
// platform limits, the limit itself (returned in details.limits).
type Problems struct {
	Fields map[string]string
	Limits map[string]int
}

// NewProblems returns an empty set.
func NewProblems() *Problems {
	return &Problems{Fields: map[string]string{}, Limits: map[string]int{}}
}

// Add records a field failure.
func (p *Problems) Add(field, msg string) { p.Fields[field] = msg }

// AddLimit records a failure against a platform limit.
func (p *Problems) AddLimit(field, msg string, limit int) {
	p.Fields[field] = msg
	p.Limits[field] = limit
}

// Empty reports whether nothing failed.
func (p *Problems) Empty() bool { return len(p.Fields) == 0 }

var slugPattern = regexp.MustCompile(`^[a-z0-9-]{3,40}$`)

// ValidSlug reports whether s is 3 to 40 lowercase letters, digits and hyphens.
func ValidSlug(s string) bool { return slugPattern.MatchString(s) }

// ValidCategory reports whether c is a known category.
func ValidCategory(c string) bool { return contains(Categories, c) }

// ValidRole reports whether r is a provider role.
func ValidRole(r string) bool {
	return r == RoleOwner || r == RoleReceptionist || r == RoleStaff
}

// Text trims raw and checks it has between minLen and maxLen characters.
func Text(raw string, minLen, maxLen int) (string, bool) {
	s := strings.TrimSpace(raw)
	n := utf8.RuneCountInString(s)
	return s, n >= minLen && n <= maxLen
}

// OptionalText trims raw; an empty result means "not set". ok is false when
// the trimmed value is longer than maxLen.
func OptionalText(raw *string, maxLen int) (value *string, ok bool) {
	if raw == nil {
		return nil, true
	}
	s := strings.TrimSpace(*raw)
	if s == "" {
		return nil, true
	}
	if utf8.RuneCountInString(s) > maxLen {
		return nil, false
	}
	return &s, true
}

// ValidLocation reports whether lat and lng are a real coordinate pair.
func ValidLocation(lat, lng float64) bool {
	return lat >= -90 && lat <= 90 && lng >= -180 && lng <= 180 && !(lat == 0 && lng == 0)
}

// Settings are the patchable booking rules of a provider (TSP §4.12).
type Settings struct {
	BookingMode                  string
	ResponseWindowMinutes        int
	ApprovalCutoffMinutes        int
	DepositWindowMinutes         int
	MinNoticeMinutes             int
	MaxAdvanceDays               int
	GraceMinutes                 int
	MaxFutureBookingsPerCustomer int
	RequireVerifiedPhone         bool
}

// ValidateSettings checks booking rules against their ranges and the platform
// limits. verifiedPhoneAvailable is the decision-30 feature flag.
func ValidateSettings(s Settings, l Limits, verifiedPhoneAvailable bool, p *Problems) {
	if s.BookingMode != BookingModeInstant && s.BookingMode != BookingModeApproval {
		p.Add("booking_mode", "must be instant or approval")
	}
	between(p, "response_window_minutes", s.ResponseWindowMinutes, MinResponseWindowMinutes, MaxResponseWindowMinutes)
	between(p, "approval_cutoff_minutes", s.ApprovalCutoffMinutes, MinApprovalCutoffMinutes, MaxApprovalCutoffMinutes)
	between(p, "deposit_window_minutes", s.DepositWindowMinutes, MinDepositWindowMinutes, MaxDepositWindowMinutes)
	between(p, "min_notice_minutes", s.MinNoticeMinutes, 0, MaxMinNoticeMinutes)
	between(p, "max_advance_days", s.MaxAdvanceDays, MinMaxAdvanceDays, MaxMaxAdvanceDays)
	between(p, "grace_minutes", s.GraceMinutes, MinGraceMinutes, MaxGraceMinutes)
	switch {
	case s.MaxFutureBookingsPerCustomer < 1:
		p.Add("max_future_bookings_per_customer", "must be at least 1")
	case s.MaxFutureBookingsPerCustomer > l.MaxFuturePerProvider:
		p.AddLimit("max_future_bookings_per_customer", "must not be above the platform limit", l.MaxFuturePerProvider)
	}
	if s.RequireVerifiedPhone && !verifiedPhoneAvailable {
		p.Add("require_verified_phone", "is not available yet")
	}
}

// Policy is a policy version's rule set (TSP §3.2 policy_versions).
type Policy struct {
	CancellationCutoffHours int
	LateCancelConsequence   string
	RescheduleLimit         int
	DepositType             string
	DepositValue            int64
}

// ValidatePolicy checks a new policy version against FR-081 and the platform limits.
func ValidatePolicy(pol Policy, l Limits, p *Problems) {
	switch {
	case pol.CancellationCutoffHours < 0:
		p.Add("cancellation_cutoff_hours", "must not be negative")
	case pol.CancellationCutoffHours > l.MaxCancellationCutoffHours:
		p.AddLimit("cancellation_cutoff_hours", "must not be above the platform limit", l.MaxCancellationCutoffHours)
	}
	if !contains(LateConsequences, pol.LateCancelConsequence) {
		p.Add("late_cancel_consequence", "must be none, deposit_forfeited or strike")
	}
	switch {
	case pol.RescheduleLimit < 0:
		p.Add("reschedule_limit", "must not be negative")
	case pol.RescheduleLimit > l.MaxRescheduleLimit:
		p.AddLimit("reschedule_limit", "must not be above the platform limit", l.MaxRescheduleLimit)
	}
	switch pol.DepositType {
	case DepositNone:
		if pol.DepositValue != 0 {
			p.Add("deposit_value", "must be 0 when there is no deposit")
		}
	case DepositFixed:
		if pol.DepositValue <= 0 {
			p.Add("deposit_value", "must be more than 0")
		}
	case DepositPercent:
		switch {
		case pol.DepositValue <= 0:
			p.Add("deposit_value", "must be more than 0")
		case pol.DepositValue > int64(l.MaxDepositPercentBP):
			p.AddLimit("deposit_value", "must not be above the platform limit", l.MaxDepositPercentBP)
		}
	default:
		p.Add("deposit_type", "must be none, fixed or percent")
	}
	if pol.LateCancelConsequence == ConsequenceDepositForfeited && pol.DepositType == DepositNone {
		p.Add("late_cancel_consequence", "needs a deposit to forfeit")
	}
}

// HasDeposit reports whether the policy asks for a deposit.
func (pol Policy) HasDeposit() bool { return pol.DepositType != DepositNone }

// FixedDepositAbovePrice reports the FR-080 rule: a fixed deposit may not be
// more than the service price.
func FixedDepositAbovePrice(pol Policy, priceMinor int64) bool {
	return pol.DepositType == DepositFixed && pol.DepositValue > priceMinor
}

// Service is the editable part of a service (TSP §4.16).
type Service struct {
	Name                string
	DurationMinutes     int
	BufferBeforeMinutes int
	BufferAfterMinutes  int
	PriceMinor          int64
}

// ValidateService checks FR-080 ranges with the platform maximum duration.
func ValidateService(s Service, l Limits, p *Problems) {
	if n := utf8.RuneCountInString(strings.TrimSpace(s.Name)); n < 1 || n > MaxServiceNameLength {
		p.Add("name", "must be 1 to 80 characters")
	}
	switch {
	case s.DurationMinutes < 1:
		p.Add("duration_minutes", "must be at least 1")
	case s.DurationMinutes > l.MaxServiceMinutes:
		p.AddLimit("duration_minutes", "must not be above the platform limit", l.MaxServiceMinutes)
	}
	between(p, "buffer_before_minutes", s.BufferBeforeMinutes, 0, MaxBufferMinutes)
	between(p, "buffer_after_minutes", s.BufferAfterMinutes, 0, MaxBufferMinutes)
	if s.PriceMinor < 0 {
		p.Add("price_minor", "must not be negative")
	}
}

// Option is a service option.
type Option struct {
	Name            string
	ExtraMinutes    int
	ExtraPriceMinor int64
}

// ValidateOption checks an option's ranges.
func ValidateOption(o Option, p *Problems) {
	if n := utf8.RuneCountInString(strings.TrimSpace(o.Name)); n < 1 || n > MaxOptionNameLength {
		p.Add("name", "must be 1 to 80 characters")
	}
	between(p, "extra_minutes", o.ExtraMinutes, 0, MaxOptionMinutes)
	if o.ExtraPriceMinor < 0 {
		p.Add("extra_price_minor", "must not be negative")
	}
}

// Reasons a service cannot be booked (TSP §4.12, UFS PRV-22).
const (
	ReasonNoStaff                  = "no_staff"
	ReasonNoPolicy                 = "no_policy"
	ReasonNeedsPaymentInstructions = "needs_payment_instructions"
	ReasonDeleted                  = "deleted"
)

// ServiceFacts is what bookability depends on.
type ServiceFacts struct {
	Deleted             bool
	EligibleStaffCount  int
	EffectivePolicy     *Policy // the service override, else the provider default
	PaymentInstructions bool
}

// Bookability returns why a service cannot be booked; empty means bookable
// (S04-T10). Used by the services list, search (S15) and booking (S06).
func Bookability(f ServiceFacts) []string {
	if f.Deleted {
		return []string{ReasonDeleted}
	}
	var reasons []string
	if f.EligibleStaffCount == 0 {
		reasons = append(reasons, ReasonNoStaff)
	}
	if f.EffectivePolicy == nil {
		reasons = append(reasons, ReasonNoPolicy)
		return reasons
	}
	if f.EffectivePolicy.HasDeposit() && !f.PaymentInstructions {
		reasons = append(reasons, ReasonNeedsPaymentInstructions)
	}
	return reasons
}

func between(p *Problems, field string, v, lo, hi int) {
	if v < lo || v > hi {
		p.Add(field, "must be between "+strconv.Itoa(lo)+" and "+strconv.Itoa(hi))
	}
}

func contains(list []string, v string) bool { return slices.Contains(list, v) }
