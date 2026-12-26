package usecase

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// maxServices is how many services one visit may take.
const maxServices = 5

// visitServices lists the services of one visit: the first, then the added
// ones in the order they were chosen, each once.
func visitServices(first string, added []string) []string {
	out := []string{first}
	for _, sid := range added {
		if sid != "" && !slices.Contains(out, sid) {
			out = append(out, sid)
		}
	}
	return out
}

func checkServiceCount(ids []string) error {
	if len(ids) > maxServices {
		return fieldError("added_service_ids", fmt.Sprintf("must make at most %d services in all", maxServices))
	}
	return nil
}

// combineServices makes one service of several done in one go: the names,
// minutes and prices add up, and the longest buffers apply. The services must
// be sold on the same terms, since one booking has one policy.
func combineServices(rows []sqlcgen.GetBookingServiceRow, defaultPolicy pgtype.Text) (sqlcgen.GetBookingServiceRow, error) {
	policyOf := func(r sqlcgen.GetBookingServiceRow) pgtype.Text {
		if r.PolicyVersionID.Valid {
			return r.PolicyVersionID
		}
		return defaultPolicy
	}
	out := rows[0]
	names := []string{out.Name}
	for _, r := range rows[1:] {
		if policyOf(r) != policyOf(out) || r.Currency != out.Currency {
			return out, fieldError("added_service_ids", "must have the same policy as the first service")
		}
		names = append(names, r.Name)
		out.DurationMinutes += r.DurationMinutes
		out.PriceMinor += r.PriceMinor
		out.BufferBeforeMinutes = max(out.BufferBeforeMinutes, r.BufferBeforeMinutes)
		out.BufferAfterMinutes = max(out.BufferAfterMinutes, r.BufferAfterMinutes)
		out.Sensitive = out.Sensitive || r.Sensitive
	}
	out.Name = strings.Join(names, " + ")
	out.ArrivalNotes = arrivalNotes(rows)
	return out, nil
}

// arrivalNotes joins what the services ask of the customer, each note once.
func arrivalNotes(rows []sqlcgen.GetBookingServiceRow) pgtype.Text {
	var notes []string
	for _, r := range rows {
		if n := r.ArrivalNotes.String; n != "" && !slices.Contains(notes, n) {
			notes = append(notes, n)
		}
	}
	return pgtype.Text{String: strings.Join(notes, "\n"), Valid: len(notes) > 0}
}

// liveServices reads the services of a booking that are still offered.
func liveServices(ctx context.Context, q *sqlcgen.Queries, b lockedBooking) ([]sqlcgen.GetBookingServiceRow, error) {
	var rows []sqlcgen.GetBookingServiceRow
	for _, sid := range b.services() {
		row, err := q.GetBookingService(ctx, sqlcgen.GetBookingServiceParams{ID: sid, ProviderID: b.ProviderID})
		switch {
		case err == nil:
			rows = append(rows, row)
		case !isNotFound(err):
			return nil, err
		}
	}
	return rows, nil
}
