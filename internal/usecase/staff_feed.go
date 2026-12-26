package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// feedHistory is how far back a feed reaches, so that a synced calendar keeps
// the week that just passed.
const feedHistory = 7 * 24 * time.Hour

// RotateFeedKey makes a new calendar feed link and stops the old one. Owners
// do it for any calendar, staff for their own (S07-T07).
func (s *BookingService) RotateFeedKey(ctx context.Context, c Caller, providerID, staffID string) (string, error) {
	key, hash, err := auth.GenerateOpaqueToken()
	if err != nil {
		return "", err
	}
	now := s.d.Clock.Now()
	err = inProviderTx(ctx, s.d.DB, c, providerID, AnyMember, now, func(ctx context.Context, tx pgx.Tx, m Member) error {
		if !m.IsOwner() && (m.Role != provider.RoleStaff || m.StaffID != staffID) {
			return errs.New(errs.NotFound)
		}
		n, err := repository.Queries(tx).SetStaffFeedKey(ctx, sqlcgen.SetStaffFeedKeyParams{
			ID: staffID, ProviderID: providerID, KeyHash: hash, Now: repository.Timestamptz(now),
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return errs.New(errs.NotFound)
		}
		_, err = s.d.Audit.Write(ctx, tx, repository.AuditEntry{
			ActorUserID: c.UserID, ActorRole: m.Role, ProviderID: providerID, Action: "staff.feed_link_created",
			TargetType: "staff", TargetID: staffID, RequestID: c.RequestID,
		})
		return err
	})
	if err != nil {
		return "", err
	}
	return s.d.APIBaseURL + "/v1/staff/" + url.PathEscape(staffID) + "/calendar.ics?key=" + url.QueryEscape(key), nil
}

// StaffFeed renders the calendar behind a feed link, or returns 404.
func (s *BookingService) StaffFeed(ctx context.Context, staffID, key string) (string, error) {
	if key == "" {
		return "", errs.New(errs.NotFound)
	}
	now := s.d.Clock.Now()
	var events []booking.FeedEvent
	err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeToken, StaffID: staffID}, func(ctx context.Context, tx pgx.Tx) error {
		if err := repository.CheckStaffFeedKey(ctx, tx, staffID, auth.HashToken(key)); err != nil {
			return notFoundOr(err)
		}
		rows, err := repository.Queries(tx).ListFeedBookings(ctx, sqlcgen.ListFeedBookingsParams{
			StaffID: staffID, Now: repository.Timestamptz(now), Since: repository.Timestamptz(now.Add(-feedHistory)),
		})
		if err != nil {
			return err
		}
		events = make([]booking.FeedEvent, len(rows))
		for i, r := range rows {
			var snap booking.Snapshot
			if err := json.Unmarshal(r.Snapshot, &snap); err != nil {
				return fmt.Errorf("decode snapshot of %s: %w", r.ID, err)
			}
			events[i] = booking.FeedEvent{
				ID: r.ID, ServiceName: snap.ServiceName, Sensitive: snap.Sensitive, AttendeeName: r.AttendeeName,
				Status: booking.Status(r.Status), Version: int(r.Version),
				Start: r.StartAt.Time, End: r.EndAt.Time, UpdatedAt: r.UpdatedAt.Time,
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return booking.Feed(events), nil
}
