package usecase

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/schedora/schedora/internal/domain/availability"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// Outbox events that keep availability fresh (TSP §5.3).
const (
	// EventCacheBump increments staffver:{staff_id} for each staff member.
	EventCacheBump = "cache.bump"
	// EventNextOpenSlotsRefresh recomputes next_open_slots for services of a
	// provider; no service IDs means all of them.
	EventNextOpenSlotsRefresh = "next_open_slots.refresh"
)

// CacheBumpPayload is the payload of cache.bump.
type CacheBumpPayload struct {
	ProviderID string   `json:"provider_id"`
	StaffIDs   []string `json:"staff_ids"`
}

// NextOpenSlotsRefreshPayload is the payload of next_open_slots.refresh.
type NextOpenSlotsRefreshPayload struct {
	ProviderID string   `json:"provider_id"`
	ServiceIDs []string `json:"service_ids"`
}

// emitAvailabilityChanged records, in the caller's transaction, that the time
// of staffIDs and the next open slot of serviceIDs changed. Every write that
// affects availability calls it (S05-T07); nil serviceIDs refreshes every
// service of the provider.
func emitAvailabilityChanged(ctx context.Context, tx pgx.Tx, w *repository.OutboxWriter, providerID string, staffIDs, serviceIDs []string) error {
	staff := sortedUnique(staffIDs)
	if len(staff) > 0 {
		if _, err := w.Write(ctx, tx, "provider", providerID, nil, EventCacheBump,
			CacheBumpPayload{ProviderID: providerID, StaffIDs: staff}); err != nil {
			return err
		}
	}
	services := sortedUnique(serviceIDs)
	if services == nil {
		services = []string{}
	}
	_, err := w.Write(ctx, tx, "provider", providerID, nil, EventNextOpenSlotsRefresh,
		NextOpenSlotsRefreshPayload{ProviderID: providerID, ServiceIDs: services})
	return err
}

func sortedUnique(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}

// slotSearchChunk is how many days the next-open-slot search computes at once.
const slotSearchChunk = 14

// NextOpenSlot finds the earliest offered slot of a service within the
// provider's maximum advance, or ok = false when there is none or the service
// is not bookable.
func NextOpenSlot(ctx context.Context, tx pgx.Tx, providerID, serviceID string, now time.Time) (start time.Time, staffID string, ok bool, err error) {
	t, err := loadBookingTarget(ctx, repository.Queries(tx), providerID, []string{serviceID}, nil, "")
	if err != nil || !t.bookable || len(t.staffIDs) == 0 {
		return time.Time{}, "", false, err
	}
	w := t.window(now)
	first := availability.Today(now, t.loc)
	last := availability.DateOf(now.Add(w.MaxAdvance).In(t.loc))
	for from := first; !from.After(last); from = from.AddDays(slotSearchChunk) {
		days := min(slotSearchChunk, from.DaysUntil(last)+1)
		perStaff, err := computeSlots(ctx, tx, t, t.staffIDs, from, days, now, nil)
		if err != nil {
			return time.Time{}, "", false, err
		}
		for i := range days {
			filtered := make(map[string][]availability.Slot, len(perStaff))
			for sid, dayList := range perStaff {
				filtered[sid] = w.Filter(dayList[i].Slots)
			}
			if open := availability.Combine(t.staffIDs, filtered); len(open) > 0 {
				return open[0].Start.UTC(), open[0].StaffIDs[0], true, nil
			}
		}
	}
	return time.Time{}, "", false, nil
}

// RefreshNextOpenSlots recomputes next_open_slots for serviceIDs of a provider
// (all non-deleted services when empty) inside tx. It runs in the worker.
func RefreshNextOpenSlots(ctx context.Context, tx pgx.Tx, providerID string, serviceIDs []string, now time.Time) error {
	q := repository.Queries(tx)
	if serviceIDs == nil {
		serviceIDs = []string{}
	}
	ids, err := q.ListServicesForSlotRefresh(ctx, sqlcgen.ListServicesForSlotRefreshParams{
		ProviderID: providerID, ServiceIds: serviceIDs,
	})
	if err != nil {
		return fmt.Errorf("list services for slot refresh: %w", err)
	}
	for _, sid := range ids {
		start, staffID, ok, err := NextOpenSlot(ctx, tx, providerID, sid, now)
		if err != nil {
			if e, isApp := errs.As(err); isApp && e.Code == errs.NotFound {
				// An unverified or deleted provider has no open slot.
				ok = false
			} else {
				return fmt.Errorf("next open slot of %s: %w", sid, err)
			}
		}
		params := sqlcgen.UpsertNextOpenSlotParams{
			ProviderID: providerID, ServiceID: sid, ComputedAt: repository.Timestamptz(now),
		}
		if ok {
			params.SlotStart = repository.Timestamptz(start)
			params.StaffID = pgtype.Text{String: staffID, Valid: true}
		}
		if err := q.UpsertNextOpenSlot(ctx, params); err != nil {
			return fmt.Errorf("store next open slot of %s: %w", sid, err)
		}
	}
	return nil
}
