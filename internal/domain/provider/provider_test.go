package provider

import (
	"reflect"
	"strings"
	"testing"
)

var defaultLimits = Limits{
	MaxServiceMinutes:          480,
	MaxCancellationCutoffHours: 72,
	MaxDepositPercentBP:        5000,
	MaxRescheduleLimit:         5,
	MaxFuturePerProvider:       2,
}

func TestValidSlug(t *testing.T) {
	cases := map[string]bool{
		"abc":         true,
		"abel-barber": true,
		"a1-b2":       true,
		"ab":          false,
		"Abel":        false,
		"abel_barber": false,
		"abel barber": false,
		"":            false,
		"a23456789012345678901234567890123456789": true, // 40 characters
	}
	cases[strings.Repeat("a", 40)] = true
	cases[strings.Repeat("a", 41)] = false
	for slug, want := range cases {
		if got := ValidSlug(slug); got != want {
			t.Errorf("ValidSlug(%q) = %v, want %v", slug, got, want)
		}
	}
}

func TestValidLocation(t *testing.T) {
	cases := []struct {
		lat, lng float64
		want     bool
	}{
		{9.0108, 38.7613, true},
		{0, 0, false},
		{91, 38, false},
		{9, -181, false},
		{-90, 180, true},
	}
	for _, c := range cases {
		if got := ValidLocation(c.lat, c.lng); got != c.want {
			t.Errorf("ValidLocation(%v, %v) = %v, want %v", c.lat, c.lng, got, c.want)
		}
	}
}

func validSettings() Settings {
	return Settings{
		BookingMode:                  BookingModeInstant,
		ResponseWindowMinutes:        120,
		ApprovalCutoffMinutes:        60,
		DepositWindowMinutes:         120,
		MinNoticeMinutes:             120,
		MaxAdvanceDays:               60,
		GraceMinutes:                 15,
		MaxFutureBookingsPerCustomer: 2,
	}
}

func TestValidateSettings(t *testing.T) {
	cases := []struct {
		name       string
		mutate     func(*Settings)
		phoneOn    bool
		wantFields []string
		wantLimits map[string]int
	}{
		{name: "defaults pass", mutate: func(*Settings) {}},
		{name: "unknown booking mode", mutate: func(s *Settings) { s.BookingMode = "auto" }, wantFields: []string{"booking_mode"}},
		{name: "response window at lower bound", mutate: func(s *Settings) { s.ResponseWindowMinutes = 15 }},
		{name: "response window below range", mutate: func(s *Settings) { s.ResponseWindowMinutes = 14 }, wantFields: []string{"response_window_minutes"}},
		{name: "response window above range", mutate: func(s *Settings) { s.ResponseWindowMinutes = 1441 }, wantFields: []string{"response_window_minutes"}},
		{name: "approval cutoff above range", mutate: func(s *Settings) { s.ApprovalCutoffMinutes = 721 }, wantFields: []string{"approval_cutoff_minutes"}},
		{name: "deposit window below range", mutate: func(s *Settings) { s.DepositWindowMinutes = 29 }, wantFields: []string{"deposit_window_minutes"}},
		{name: "zero minimum notice", mutate: func(s *Settings) { s.MinNoticeMinutes = 0 }},
		{name: "negative minimum notice", mutate: func(s *Settings) { s.MinNoticeMinutes = -1 }, wantFields: []string{"min_notice_minutes"}},
		{name: "max advance zero", mutate: func(s *Settings) { s.MaxAdvanceDays = 0 }, wantFields: []string{"max_advance_days"}},
		{name: "grace at upper bound", mutate: func(s *Settings) { s.GraceMinutes = 60 }},
		{name: "grace above range", mutate: func(s *Settings) { s.GraceMinutes = 61 }, wantFields: []string{"grace_minutes"}},
		{
			name:       "bookings per customer above platform cap",
			mutate:     func(s *Settings) { s.MaxFutureBookingsPerCustomer = 3 },
			wantFields: []string{"max_future_bookings_per_customer"},
			wantLimits: map[string]int{"max_future_bookings_per_customer": 2},
		},
		{name: "bookings per customer zero", mutate: func(s *Settings) { s.MaxFutureBookingsPerCustomer = 0 }, wantFields: []string{"max_future_bookings_per_customer"}},
		{name: "verified phone while switched off", mutate: func(s *Settings) { s.RequireVerifiedPhone = true }, wantFields: []string{"require_verified_phone"}},
		{name: "verified phone while switched on", mutate: func(s *Settings) { s.RequireVerifiedPhone = true }, phoneOn: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := validSettings()
			c.mutate(&s)
			p := NewProblems()
			ValidateSettings(s, defaultLimits, c.phoneOn, p)
			assertProblems(t, p, c.wantFields, c.wantLimits)
		})
	}
}

func TestValidatePolicy(t *testing.T) {
	base := Policy{CancellationCutoffHours: 24, LateCancelConsequence: "none", RescheduleLimit: 2, DepositType: DepositNone}
	cases := []struct {
		name       string
		mutate     func(*Policy)
		wantFields []string
		wantLimits map[string]int
	}{
		{name: "no deposit passes", mutate: func(*Policy) {}},
		{name: "cutoff exactly at platform limit", mutate: func(p *Policy) { p.CancellationCutoffHours = 72 }},
		{
			name:       "cutoff above platform limit",
			mutate:     func(p *Policy) { p.CancellationCutoffHours = 73 },
			wantFields: []string{"cancellation_cutoff_hours"},
			wantLimits: map[string]int{"cancellation_cutoff_hours": 72},
		},
		{name: "zero cutoff", mutate: func(p *Policy) { p.CancellationCutoffHours = 0 }},
		{
			name:       "reschedule limit above platform limit",
			mutate:     func(p *Policy) { p.RescheduleLimit = 6 },
			wantFields: []string{"reschedule_limit"},
			wantLimits: map[string]int{"reschedule_limit": 5},
		},
		{name: "percent at platform limit", mutate: func(p *Policy) { p.DepositType = DepositPercent; p.DepositValue = 5000 }},
		{
			name:       "percent above platform limit",
			mutate:     func(p *Policy) { p.DepositType = DepositPercent; p.DepositValue = 5001 },
			wantFields: []string{"deposit_value"},
			wantLimits: map[string]int{"deposit_value": 5000},
		},
		{name: "fixed deposit", mutate: func(p *Policy) { p.DepositType = DepositFixed; p.DepositValue = 10000 }},
		{name: "fixed deposit of zero", mutate: func(p *Policy) { p.DepositType = DepositFixed }, wantFields: []string{"deposit_value"}},
		{name: "value without deposit", mutate: func(p *Policy) { p.DepositValue = 5 }, wantFields: []string{"deposit_value"}},
		{name: "unknown deposit type", mutate: func(p *Policy) { p.DepositType = "half" }, wantFields: []string{"deposit_type"}},
		{name: "unknown consequence", mutate: func(p *Policy) { p.LateCancelConsequence = "fine" }, wantFields: []string{"late_cancel_consequence"}},
		{
			name:       "forfeit without a deposit",
			mutate:     func(p *Policy) { p.LateCancelConsequence = "deposit_forfeited" },
			wantFields: []string{"late_cancel_consequence"},
		},
		{
			name: "forfeit with a deposit",
			mutate: func(p *Policy) {
				p.LateCancelConsequence = "deposit_forfeited"
				p.DepositType = DepositPercent
				p.DepositValue = 2000
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pol := base
			c.mutate(&pol)
			p := NewProblems()
			ValidatePolicy(pol, defaultLimits, p)
			assertProblems(t, p, c.wantFields, c.wantLimits)
		})
	}
}

func TestValidateService(t *testing.T) {
	base := Service{Name: "Haircut", DurationMinutes: 30, PriceMinor: 35000}
	cases := []struct {
		name       string
		mutate     func(*Service)
		wantFields []string
		wantLimits map[string]int
	}{
		{name: "valid", mutate: func(*Service) {}},
		{name: "free service", mutate: func(s *Service) { s.PriceMinor = 0 }},
		{name: "blank name", mutate: func(s *Service) { s.Name = "   " }, wantFields: []string{"name"}},
		{name: "duration of one minute", mutate: func(s *Service) { s.DurationMinutes = 1 }},
		{name: "zero duration", mutate: func(s *Service) { s.DurationMinutes = 0 }, wantFields: []string{"duration_minutes"}},
		{name: "duration at platform limit", mutate: func(s *Service) { s.DurationMinutes = 480 }},
		{
			name:       "duration above platform limit",
			mutate:     func(s *Service) { s.DurationMinutes = 481 },
			wantFields: []string{"duration_minutes"},
			wantLimits: map[string]int{"duration_minutes": 480},
		},
		{name: "buffers at upper bound", mutate: func(s *Service) { s.BufferBeforeMinutes = 120; s.BufferAfterMinutes = 120 }},
		{name: "buffer above range", mutate: func(s *Service) { s.BufferAfterMinutes = 121 }, wantFields: []string{"buffer_after_minutes"}},
		{name: "negative buffer", mutate: func(s *Service) { s.BufferBeforeMinutes = -1 }, wantFields: []string{"buffer_before_minutes"}},
		{name: "negative price", mutate: func(s *Service) { s.PriceMinor = -1 }, wantFields: []string{"price_minor"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := base
			c.mutate(&s)
			p := NewProblems()
			ValidateService(s, defaultLimits, p)
			assertProblems(t, p, c.wantFields, c.wantLimits)
		})
	}
}

func TestValidateOption(t *testing.T) {
	cases := []struct {
		name       string
		opt        Option
		wantFields []string
	}{
		{name: "valid", opt: Option{Name: "Long hair", ExtraMinutes: 15, ExtraPriceMinor: 5000}},
		{name: "zero extras", opt: Option{Name: "Wash"}},
		{name: "minutes at bound", opt: Option{Name: "Wash", ExtraMinutes: 240}},
		{name: "minutes above bound", opt: Option{Name: "Wash", ExtraMinutes: 241}, wantFields: []string{"extra_minutes"}},
		{name: "negative price", opt: Option{Name: "Wash", ExtraPriceMinor: -1}, wantFields: []string{"extra_price_minor"}},
		{name: "no name", opt: Option{}, wantFields: []string{"name"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := NewProblems()
			ValidateOption(c.opt, p)
			assertProblems(t, p, c.wantFields, nil)
		})
	}
}

func TestFixedDepositAbovePrice(t *testing.T) {
	fixed := Policy{DepositType: DepositFixed, DepositValue: 10000}
	if FixedDepositAbovePrice(fixed, 10000) {
		t.Error("a deposit equal to the price is allowed")
	}
	if !FixedDepositAbovePrice(fixed, 9999) {
		t.Error("a deposit above the price is not allowed")
	}
	if FixedDepositAbovePrice(Policy{DepositType: DepositPercent, DepositValue: 5000}, 0) {
		t.Error("percentage deposits are never above the price")
	}
}

func TestBookability(t *testing.T) {
	noDeposit := &Policy{DepositType: DepositNone}
	deposit := &Policy{DepositType: DepositPercent, DepositValue: 2000}
	cases := []struct {
		name  string
		facts ServiceFacts
		want  []string
	}{
		{name: "bookable", facts: ServiceFacts{EligibleStaffCount: 1, EffectivePolicy: noDeposit}},
		{name: "no staff", facts: ServiceFacts{EffectivePolicy: noDeposit}, want: []string{ReasonNoStaff}},
		{name: "no policy", facts: ServiceFacts{EligibleStaffCount: 2}, want: []string{ReasonNoPolicy}},
		{name: "no staff and no policy", facts: ServiceFacts{}, want: []string{ReasonNoStaff, ReasonNoPolicy}},
		{
			name:  "deposit without payment instructions",
			facts: ServiceFacts{EligibleStaffCount: 1, EffectivePolicy: deposit},
			want:  []string{ReasonNeedsPaymentInstructions},
		},
		{name: "deposit with payment instructions", facts: ServiceFacts{EligibleStaffCount: 1, EffectivePolicy: deposit, PaymentInstructions: true}},
		{name: "deleted", facts: ServiceFacts{Deleted: true, EligibleStaffCount: 1, EffectivePolicy: noDeposit}, want: []string{ReasonDeleted}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Bookability(c.facts)
			if len(got) == 0 && len(c.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("Bookability = %v, want %v", got, c.want)
			}
		})
	}
}

func TestOptionalText(t *testing.T) {
	blank := "  "
	long := "abcdef"
	ok := " hi "
	if v, fine := OptionalText(nil, 5); v != nil || !fine {
		t.Error("nil stays unset")
	}
	if v, fine := OptionalText(&blank, 5); v != nil || !fine {
		t.Error("blank becomes unset")
	}
	if _, fine := OptionalText(&long, 5); fine {
		t.Error("too long fails")
	}
	if v, fine := OptionalText(&ok, 5); !fine || v == nil || *v != "hi" {
		t.Error("value is trimmed")
	}
}

func assertProblems(t *testing.T, p *Problems, wantFields []string, wantLimits map[string]int) {
	t.Helper()
	if len(p.Fields) != len(wantFields) {
		t.Fatalf("fields = %v, want %v", p.Fields, wantFields)
	}
	for _, f := range wantFields {
		if _, ok := p.Fields[f]; !ok {
			t.Fatalf("fields = %v, want %v", p.Fields, wantFields)
		}
	}
	if len(wantLimits) == 0 && len(p.Limits) == 0 {
		return
	}
	if !reflect.DeepEqual(p.Limits, wantLimits) {
		t.Fatalf("limits = %v, want %v", p.Limits, wantLimits)
	}
}

func TestReliabilityBand_Boundaries(t *testing.T) {
	t.Parallel()
	for score, want := range map[float64]string{
		100: BandReliable, 90: BandReliable, 89.99: BandUsuallyReliable, 70: BandUsuallyReliable, 69.99: "", 0: "",
	} {
		if got := ReliabilityBand(score); got != want {
			t.Errorf("band of %v = %q, want %q", score, got, want)
		}
	}
}
