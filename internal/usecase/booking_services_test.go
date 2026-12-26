package usecase

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

func text(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

func TestVisitServices_KeepsTheChosenOrderAndEachServiceOnce(t *testing.T) {
	tests := []struct {
		name  string
		added []string
		want  []string
	}{
		{"one service", nil, []string{"a"}},
		{"several", []string{"c", "b"}, []string{"a", "c", "b"}},
		{"repeats and blanks", []string{"b", "a", "", "b"}, []string{"a", "b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := visitServices("a", tt.added); !slices.Equal(got, tt.want) {
				t.Errorf("visitServices = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCheckServiceCount_AllowsFive(t *testing.T) {
	ids := []string{"a", "b", "c", "d", "e"}
	if err := checkServiceCount(ids); err != nil {
		t.Errorf("five services: %v", err)
	}
	if err := checkServiceCount(append(ids, "f")); err == nil {
		t.Error("six services were accepted")
	}
}

func TestCombineServices_AddsTimeAndPriceAndKeepsTheLongestBuffers(t *testing.T) {
	cut := sqlcgen.GetBookingServiceRow{
		ID: "cut", Name: "Haircut", DurationMinutes: 45, PriceMinor: 5000, Currency: "USD",
		BufferBeforeMinutes: 5, BufferAfterMinutes: 10, ArrivalNotes: text("Ring the bell"),
	}
	beard := sqlcgen.GetBookingServiceRow{
		ID: "beard", Name: "Beard trim", DurationMinutes: 20, PriceMinor: 2500, Currency: "USD",
		BufferBeforeMinutes: 10, Sensitive: true, ArrivalNotes: text("Ring the bell"), PolicyVersionID: text("pol_default"),
	}
	got, err := combineServices([]sqlcgen.GetBookingServiceRow{cut, beard}, text("pol_default"))
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "cut" || got.Name != "Haircut + Beard trim" || got.DurationMinutes != 65 || got.PriceMinor != 7500 ||
		got.BufferBeforeMinutes != 10 || got.BufferAfterMinutes != 10 || !got.Sensitive || got.ArrivalNotes.String != "Ring the bell" {
		t.Errorf("combined = %+v", got)
	}

	alone, err := combineServices([]sqlcgen.GetBookingServiceRow{cut}, text("pol_default"))
	if err != nil || alone != cut {
		t.Errorf("one service = %+v, %v; want it unchanged", alone, err)
	}
}

func TestCombineServices_RefusesDifferentTerms(t *testing.T) {
	first := sqlcgen.GetBookingServiceRow{Name: "Haircut", Currency: "USD"}
	for name, second := range map[string]sqlcgen.GetBookingServiceRow{
		"another policy":   {Name: "Colour", Currency: "USD", PolicyVersionID: text("pol_strict")},
		"another currency": {Name: "Colour", Currency: "EUR"},
	} {
		if _, err := combineServices([]sqlcgen.GetBookingServiceRow{first, second}, text("pol_default")); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
