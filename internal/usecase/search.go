package usecase

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/cursor"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// Search limits (TSP §4.4).
const (
	DefaultRadiusKm       = 5
	MaxRadiusKm           = 50
	minSearchText         = 2
	maxSearchText         = 80
	maxAlternatives       = 3
	noSlot          int64 = 1<<63 - 1
)

// SearchService finds businesses (S15).
type SearchService struct {
	db      *repository.DB
	clock   clock.Clock
	cursors *cursor.Signer
	outbox  *repository.OutboxWriter
}

// NewSearchService constructs a SearchService.
func NewSearchService(db *repository.DB, c clock.Clock, cursors *cursor.Signer) *SearchService {
	return &SearchService{db: db, clock: c, cursors: cursors, outbox: repository.NewOutboxWriter(c)}
}

// SearchInput is a GET /v1/search/providers query; zero values mean no filter.
type SearchInput struct {
	Lat, Lng      float64
	RadiusKm      float64
	Category      string
	Name          string
	Service       string
	PriceMaxMinor *int64
	RatingMin     float64
	LowBandwidth  bool
	Cursor        string
	Limit         int
}

// EarliestSlot is the first time a business has free.
type EarliestSlot struct {
	Start     time.Time `json:"start"`
	ServiceID string    `json:"service_id"`
	StaffID   string    `json:"staff_id"`
}

// ProviderCard is the TSP §4.4 ProviderCard. The price and the slot are those
// of the services that match the filters.
type ProviderCard struct {
	ID              string        `json:"id"`
	Slug            string        `json:"slug"`
	Name            string        `json:"name"`
	Category        string        `json:"category"`
	TimeZone        string        `json:"time_zone"`
	Location        LatLng        `json:"location"`
	DistanceKm      float64       `json:"distance_km"`
	RatingAverage   *float64      `json:"rating_average"`
	ReviewCount     int           `json:"review_count"`
	PriceFrom       MoneyView     `json:"price_from"`
	EarliestSlot    *EarliestSlot `json:"earliest_slot"`
	ReliabilityBand *string       `json:"reliability_band"`
	PhotoURL        *string       `json:"photo_url,omitempty"`
}

// SearchAlternatives is offered when nothing matches.
type SearchAlternatives struct {
	Providers []ProviderCard `json:"providers"`
}

// SearchPage is one page of results.
type SearchPage struct {
	Items        []ProviderCard      `json:"items"`
	NextCursor   *string             `json:"next_cursor"`
	Alternatives *SearchAlternatives `json:"alternatives,omitempty"`
}

// searchCursor is the place of the last card in the order, and the moment the
// first page was read at, so that all pages are in the same order.
type searchCursor struct {
	AsOf        time.Time `json:"t"`
	Band        int32     `json:"b"`
	Slot        int64     `json:"s"`
	Reliability float64   `json:"r"`
	Rating      float64   `json:"a"`
	ID          string    `json:"i"`
}

func (in *SearchInput) normalize() error {
	in.Name, in.Service = strings.TrimSpace(in.Name), strings.TrimSpace(in.Service)
	fields := map[string]string{}
	if !(in.Lat >= -90 && in.Lat <= 90) {
		fields["lat"] = "must be between -90 and 90"
	}
	if !(in.Lng >= -180 && in.Lng <= 180) {
		fields["lng"] = "must be between -180 and 180"
	}
	if !(in.RadiusKm >= 1 && in.RadiusKm <= MaxRadiusKm) {
		fields["radius_km"] = "must be between 1 and 50"
	}
	if in.Category != "" && !slices.Contains(provider.Categories, in.Category) {
		fields["category"] = "must be one of " + strings.Join(provider.Categories, ", ")
	}
	if !validSearchText(in.Name) {
		fields["q"] = "must have 2 to 80 characters"
	}
	if !validSearchText(in.Service) {
		fields["service_q"] = "must have 2 to 80 characters"
	}
	if in.PriceMaxMinor != nil && *in.PriceMaxMinor < 1 {
		fields["price_max_minor"] = "must be more than 0"
	}
	if in.RatingMin != 0 && !(in.RatingMin >= 1 && in.RatingMin <= 5) {
		fields["rating_min"] = "must be between 1 and 5"
	}
	if len(fields) > 0 {
		return errs.New(errs.ValidationFailed).WithDetails(map[string]any{"fields": fields})
	}
	return nil
}

func validSearchText(s string) bool {
	n := utf8.RuneCountInString(s)
	return n == 0 || (n >= minSearchText && n <= maxSearchText && !strings.ContainsRune(s, 0))
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func (in SearchInput) params(now time.Time, radiusKm float64, limit int) sqlcgen.SearchProvidersParams {
	p := sqlcgen.SearchProvidersParams{
		Now: repository.Timestamptz(now), Lat: in.Lat, Lng: in.Lng, RadiusM: radiusKm * 1000,
		Category: repository.OptionalText(in.Category), RatingMin: in.RatingMin, RowLimit: int32(limit), // #nosec G115 -- at most 101
	}
	if in.Name != "" {
		p.Name, p.NamePattern = repository.OptionalText(in.Name), repository.OptionalText("%"+likeEscaper.Replace(in.Name)+"%")
	}
	if in.Service != "" {
		p.Service, p.ServicePattern = repository.OptionalText(in.Service), repository.OptionalText("%"+likeEscaper.Replace(in.Service)+"%")
	}
	if in.PriceMaxMinor != nil {
		p.PriceMax = pgtype.Int8{Int64: *in.PriceMaxMinor, Valid: true}
	}
	return p
}

// Search returns a page of businesses, nearest band and earliest slot first
// (S15-T01). An empty first page brings up to three businesses within twice
// the distance (S15-T02).
func (s *SearchService) Search(ctx context.Context, in SearchInput) (SearchPage, error) {
	if err := in.normalize(); err != nil {
		return SearchPage{}, err
	}
	now := s.clock.Now()
	asOf := now
	var after *searchCursor
	if in.Cursor != "" {
		after = &searchCursor{}
		if err := s.cursors.Decode(in.Cursor, after); err != nil {
			return SearchPage{}, fieldError("cursor", "invalid or expired")
		}
		asOf = after.AsOf
	}
	out := SearchPage{Items: []ProviderCard{}}
	err := s.db.InTx(ctx, repository.Scope{Kind: repository.ScopePublic}, func(ctx context.Context, tx pgx.Tx) error {
		out = SearchPage{Items: []ProviderCard{}}
		q := repository.Queries(tx)
		params := in.params(asOf, in.RadiusKm, in.Limit+1)
		if after != nil {
			params.HasCursor, params.AfterBand, params.AfterSlot = true, after.Band, after.Slot
			params.AfterReliability, params.AfterRating, params.AfterID = after.Reliability, after.Rating, after.ID
		}
		rows, err := q.SearchProviders(ctx, params)
		if err != nil {
			return err
		}
		if len(rows) > in.Limit {
			rows = rows[:in.Limit]
			last := rows[in.Limit-1]
			next, err := s.cursors.Encode(searchCursor{
				AsOf: asOf, Band: last.OrderBand, Slot: last.OrderSlot,
				Reliability: last.OrderReliability, Rating: last.OrderRating, ID: last.ID,
			})
			if err != nil {
				return err
			}
			out.NextCursor = &next
		}
		if len(rows) == 0 && after == nil {
			wider, err := q.SearchProviders(ctx, in.params(now, 2*in.RadiusKm, maxAlternatives))
			if err != nil {
				return err
			}
			out.Alternatives = &SearchAlternatives{Providers: in.cards(wider)}
			return s.refreshStale(ctx, tx, wider)
		}
		dropPassedSlots(rows, now)
		out.Items = in.cards(rows)
		return s.refreshStale(ctx, tx, rows)
	})
	return out, err
}

// dropPassedSlots marks the slots as outdated that were still open when the
// first page was read. Their place in the order stays.
func dropPassedSlots(rows []sqlcgen.SearchProvidersRow, now time.Time) {
	for i := range rows {
		r := &rows[i]
		from := now.Add(time.Duration(r.MinNoticeMinutes) * time.Minute)
		if r.SlotStart.Valid && r.SlotStart.Time.Before(from) {
			r.SlotStart.Valid = false
			r.StaleServiceIds = append(r.StaleServiceIds, r.SlotServiceID)
		}
	}
}

func (in SearchInput) cards(rows []sqlcgen.SearchProvidersRow) []ProviderCard {
	out := make([]ProviderCard, 0, len(rows))
	for _, r := range rows {
		c := ProviderCard{
			ID: r.ID, Slug: r.Slug, Name: r.Name, Category: r.Category, TimeZone: r.TimeZone, Location: LatLng{Lat: r.Lat, Lng: r.Lng},
			// Tenths: a precise distance would suggest a precise route.
			DistanceKm:  float64(int(r.DistanceM/100+0.5)) / 10,
			ReviewCount: int(r.ReviewCount), PriceFrom: MoneyView{AmountMinor: r.PriceMinor, Currency: r.Currency},
			ReliabilityBand: nonEmpty(provider.ReliabilityBand(r.ReliabilityScore)),
		}
		if r.ReviewCount > 0 {
			rating := r.Rating
			c.RatingAverage = &rating
		}
		if r.SlotStart.Valid {
			c.EarliestSlot = &EarliestSlot{Start: r.SlotStart.Time.UTC(), ServiceID: r.SlotServiceID, StaffID: r.SlotStaffID}
		}
		if !in.LowBandwidth {
			c.PhotoURL = photoURL(r.PhotoAttachmentID)
		}
		out = append(out, c)
	}
	return out
}

// refreshStale asks the worker for new slots of the services whose stored one
// is outdated (S15-T03), unless a refresh of that business is waiting already.
func (s *SearchService) refreshStale(ctx context.Context, tx pgx.Tx, rows []sqlcgen.SearchProvidersRow) error {
	stale := map[string][]string{}
	var ids []string
	for _, r := range rows {
		if len(r.StaleServiceIds) > 0 {
			stale[r.ID] = r.StaleServiceIds
			ids = append(ids, r.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	due, err := repository.Queries(tx).ListProvidersWithoutSlotRefresh(ctx, ids)
	if err != nil {
		return err
	}
	for _, id := range due {
		if err := emitAvailabilityChanged(ctx, tx, s.outbox, id, nil, stale[id]); err != nil {
			return err
		}
	}
	return nil
}
