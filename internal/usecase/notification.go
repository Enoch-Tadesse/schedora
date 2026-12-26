package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/cursor"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/platform/push"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// declinedFromNotification is the reason a one-tap decline records.
const declinedFromNotification = "Declined from notification"

// NotificationDeps holds the dependencies of NotificationService.
type NotificationDeps struct {
	DB      *repository.DB
	Clock   clock.Clock
	Cursors *cursor.Signer
	Signer  *push.Signer
	// PublicKey is the VAPID key that browsers subscribe with.
	PublicKey string
	Endpoints push.Endpoints
	Bookings  *BookingService
}

// NotificationService serves the inbox, devices, receipts and notification
// buttons (TSP §4.11).
type NotificationService struct{ d NotificationDeps }

// NewNotificationService returns a NotificationService.
func NewNotificationService(d NotificationDeps) *NotificationService {
	return &NotificationService{d: d}
}

// NotificationView is the TSP §4.11 Notification.
type NotificationView struct {
	ID        string     `json:"id"`
	Type      string     `json:"type"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	DeepLink  string     `json:"deep_link"`
	BookingID *string    `json:"booking_id"`
	Urgent    bool       `json:"urgent"`
	ReadAt    *time.Time `json:"read_at"`
	CreatedAt time.Time  `json:"created_at"`
}

// NotificationsPage is one page of an inbox.
type NotificationsPage struct {
	Items       []NotificationView `json:"items"`
	NextCursor  *string            `json:"next_cursor"`
	UnreadCount int64              `json:"unread_count"`
}

const (
	scopeInbox    = "inbox"
	scopeFailures = "notification_failures"
)

func (s *NotificationService) asUser(ctx context.Context, userID string, fn func(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries) error) error {
	return s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, tx, repository.Queries(tx))
	})
}

// position reads a cursor of the given list, or returns a field error.
func (s *NotificationService) position(raw, scope string) (bookingCursor, error) {
	var pos bookingCursor
	if err := s.d.Cursors.Decode(raw, &pos); err != nil || pos.Scope != scope {
		return pos, fieldError("cursor", "invalid or expired")
	}
	return pos, nil
}

// List returns a page of the inbox, newest first.
func (s *NotificationService) List(ctx context.Context, userID string, unreadOnly bool, rawCursor string, limit int) (NotificationsPage, error) {
	params := sqlcgen.ListInboxParams{UserID: userID, UnreadOnly: unreadOnly, RowLimit: int32(limit + 1)} // #nosec G115 -- limit is at most 50
	if rawCursor != "" {
		pos, err := s.position(rawCursor, scopeInbox)
		if err != nil {
			return NotificationsPage{}, err
		}
		params.BeforeCreated, params.BeforeID = repository.Timestamptz(time.UnixMicro(pos.At)), pgText(pos.ID)
	}
	out := NotificationsPage{Items: []NotificationView{}}
	err := s.asUser(ctx, userID, func(ctx context.Context, _ pgx.Tx, q *sqlcgen.Queries) error {
		rows, err := q.ListInbox(ctx, params)
		if err != nil {
			return err
		}
		if len(rows) > limit {
			rows = rows[:limit]
			last := rows[limit-1]
			next, err := s.d.Cursors.Encode(bookingCursor{Scope: scopeInbox, At: last.CreatedAt.Time.UnixMicro(), ID: last.ID})
			if err != nil {
				return err
			}
			out.NextCursor = &next
		}
		for _, r := range rows {
			v := NotificationView{
				ID: r.ID, Type: r.Type, Title: r.Title, Body: r.Body, DeepLink: r.DeepLink, BookingID: nonEmpty(r.BookingID.String),
				Urgent: r.Urgent, CreatedAt: r.CreatedAt.Time.UTC(),
			}
			if r.ReadAt.Valid {
				at := r.ReadAt.Time.UTC()
				v.ReadAt = &at
			}
			out.Items = append(out.Items, v)
		}
		out.UnreadCount, err = q.CountUnread(ctx, userID)
		return err
	})
	return out, err
}

// MarkRead marks one of the person's notifications as read.
func (s *NotificationService) MarkRead(ctx context.Context, userID, notificationID string) error {
	return s.asUser(ctx, userID, func(ctx context.Context, _ pgx.Tx, q *sqlcgen.Queries) error {
		n, err := q.MarkNotificationRead(ctx, sqlcgen.MarkNotificationReadParams{
			ID: notificationID, UserID: userID, Now: repository.Timestamptz(s.d.Clock.Now()),
		})
		if err == nil && n == 0 {
			return errs.New(errs.NotFound)
		}
		return err
	})
}

// ReadAllView says how many notifications were unread.
type ReadAllView struct {
	Updated int64 `json:"updated"`
}

// MarkAllRead empties the unread count.
func (s *NotificationService) MarkAllRead(ctx context.Context, userID string) (ReadAllView, error) {
	var out ReadAllView
	err := s.asUser(ctx, userID, func(ctx context.Context, _ pgx.Tx, q *sqlcgen.Queries) (err error) {
		out.Updated, err = q.MarkAllNotificationsRead(ctx, sqlcgen.MarkAllNotificationsReadParams{
			UserID: userID, Now: repository.Timestamptz(s.d.Clock.Now()),
		})
		return err
	})
	return out, err
}

// PublicKeyView is the key browsers subscribe with.
type PublicKeyView struct {
	Key string `json:"key"`
}

// PublicKey returns the VAPID public key.
func (s *NotificationService) PublicKey() PublicKeyView { return PublicKeyView{Key: s.d.PublicKey} }

// SubscribeRequest is a browser's push subscription.
type SubscribeRequest struct {
	// SessionID is the sign-in the browser belongs to; its pushes end with it.
	SessionID                        string
	Endpoint, P256dh, Auth, Platform string
}

// SubscriptionView names a saved browser.
type SubscriptionView struct {
	ID string `json:"id"`
}

// Subscribe saves the browser and reports whether it is new.
func (s *NotificationService) Subscribe(ctx context.Context, userID string, r SubscribeRequest) (SubscriptionView, bool, error) {
	if len(r.Endpoint) > 2048 || s.d.Endpoints.Check(r.Endpoint) != nil {
		return SubscriptionView{}, false, fieldError("endpoint", "must be an address of a known push service")
	}
	if push.CheckKeys(r.P256dh, r.Auth) != nil {
		return SubscriptionView{}, false, fieldError("keys", "must be the keys of a push subscription")
	}
	if !slices.Contains([]string{"android", "ios", "desktop"}, r.Platform) {
		return SubscriptionView{}, false, fieldError("platform", "must be android, ios or desktop")
	}
	var out SubscriptionView
	created := false
	err := s.asUser(ctx, userID, func(ctx context.Context, tx pgx.Tx, _ *sqlcgen.Queries) (err error) {
		out.ID, created, err = repository.SavePushSubscription(ctx, tx, repository.PushSubscription{
			ID: id.New(id.PushSubscription), UserID: userID, SessionID: r.SessionID, Endpoint: r.Endpoint, P256dh: r.P256dh, Auth: r.Auth, Platform: r.Platform,
		}, s.d.Clock.Now())
		return err
	})
	return out, created, err
}

// Unsubscribe stops pushes to one of the person's browsers.
func (s *NotificationService) Unsubscribe(ctx context.Context, userID, subscriptionID string) error {
	return s.asUser(ctx, userID, func(ctx context.Context, _ pgx.Tx, q *sqlcgen.Queries) error {
		n, err := q.DeletePushSubscription(ctx, sqlcgen.DeletePushSubscriptionParams{
			ID: subscriptionID, UserID: userID, Now: repository.Timestamptz(s.d.Clock.Now()),
		})
		if err == nil && n == 0 {
			return errs.New(errs.NotFound)
		}
		return err
	})
}

// Receipt records that a device showed a push. An unknown or expired token is
// ignored without saying so.
func (s *NotificationService) Receipt(ctx context.Context, token string) error {
	if token == "" {
		return fieldError("receipt_token", "is required")
	}
	now := s.d.Clock.Now()
	deliveryID, ok := s.d.Signer.CheckReceipt(token, now)
	if !ok {
		return nil
	}
	return s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopePublic}, func(ctx context.Context, tx pgx.Tx) error {
		return repository.RecordPushReceipt(ctx, tx, deliveryID, now)
	})
}

// ActionResult is a booking after its request was answered.
type ActionResult struct {
	BookingID string         `json:"booking_id"`
	Status    booking.Status `json:"status"`
}

// NotificationAction is a resolved button token.
type NotificationAction struct{ ref repository.ActionTokenRef }

// UserID is whose notification it was.
func (a NotificationAction) UserID() string { return a.ref.UserID }

// ResolveAction finds the token of a notification button, or returns 404.
func (s *NotificationService) ResolveAction(ctx context.Context, token string) (NotificationAction, error) {
	var a NotificationAction
	err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopePublic}, func(ctx context.Context, tx pgx.Tx) (err error) {
		a.ref, err = repository.LookupActionToken(ctx, tx, auth.HashToken(token))
		return notFoundOr(err)
	})
	return a, err
}

// Act answers a booking request from its notification (AC-059). It is the same
// transition as in the app, with the membership read again; the token is used
// up only when the answer goes through.
func (s *NotificationService) Act(ctx context.Context, a NotificationAction, action, requestID string) (ActionResult, error) {
	t := a.ref
	now := s.d.Clock.Now()
	if t.UsedAt.Valid || !now.Before(t.ExpiresAt.Time) {
		return ActionResult{}, errs.New(errs.ActionLinkExpired)
	}
	if !slices.Contains(t.AllowedActions, action) {
		return ActionResult{}, fieldError("action", "must be approve or decline")
	}
	c := Caller{UserID: t.UserID, RequestID: requestID}
	if t.MFAVerifiedAt.Valid {
		c.MFAVerifiedAt = &t.MFAVerifiedAt.Time
	}
	if err := s.d.Bookings.CheckMember(ctx, c, t.ProviderID, DeskOnly); err != nil {
		return ActionResult{}, err
	}
	var out BookingView
	scope := repository.Scope{Kind: repository.ScopeProvider, UserID: t.UserID, ProviderID: t.ProviderID}
	err := s.d.DB.InTx(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
		used, err := repository.Queries(tx).UseActionToken(ctx, sqlcgen.UseActionTokenParams{ID: t.TokenID, Now: repository.Timestamptz(now)})
		if err != nil {
			return err
		}
		if used == 0 {
			return errs.New(errs.ActionLinkExpired)
		}
		if action == ActionApprove {
			out, err = s.d.Bookings.Approve(ctx, tx, c, t.ProviderID, t.BookingID, int(t.ExpectedVersion))
		} else {
			out, err = s.d.Bookings.Decline(ctx, tx, c, t.ProviderID, t.BookingID, int(t.ExpectedVersion), declinedFromNotification)
		}
		return err
	})
	if err != nil {
		return ActionResult{}, err
	}
	return ActionResult{BookingID: out.ID, Status: out.Status}, nil
}

// FailureView is a customer whom the latest message did not reach.
type FailureView struct {
	NotificationID    string    `json:"notification_id"`
	BookingID         string    `json:"booking_id"`
	CustomerFirstName string    `json:"customer_first_name"`
	CustomerPhone     *string   `json:"customer_phone_e164"`
	Type              string    `json:"type"`
	ServiceName       string    `json:"service_name"`
	AppointmentStart  time.Time `json:"appointment_start"`
	FailedAt          time.Time `json:"failed_at"`
}

// FailuresPage is one page of them.
type FailuresPage struct {
	Items      []FailureView `json:"items"`
	NextCursor *string       `json:"next_cursor"`
	TimeZone   string        `json:"time_zone"`
}

// Failures lists customers whom the business has to call (PRV-37).
func (s *NotificationService) Failures(ctx context.Context, c Caller, providerID, rawCursor string, limit int) (FailuresPage, error) {
	params := sqlcgen.ListNotificationFailuresParams{ProviderID: providerID, RowLimit: int32(limit + 1)} // #nosec G115 -- limit is at most 50
	if rawCursor != "" {
		pos, err := s.position(rawCursor, scopeFailures)
		if err != nil {
			return FailuresPage{}, err
		}
		params.BeforeCreated, params.BeforeID = repository.Timestamptz(time.UnixMicro(pos.At)), pgText(pos.ID)
	}
	out := FailuresPage{Items: []FailureView{}}
	err := inProviderTx(ctx, s.d.DB, c, providerID, DeskOnly, s.d.Clock.Now(), func(ctx context.Context, tx pgx.Tx, _ Member) error {
		q := repository.Queries(tx)
		var err error
		if out.TimeZone, err = q.GetProviderTimeZone(ctx, providerID); err != nil {
			return err
		}
		rows, err := q.ListNotificationFailures(ctx, params)
		if err != nil {
			return err
		}
		if len(rows) > limit {
			rows = rows[:limit]
			last := rows[limit-1]
			next, err := s.d.Cursors.Encode(bookingCursor{Scope: scopeFailures, At: last.CreatedAt.Time.UnixMicro(), ID: last.ID})
			if err != nil {
				return err
			}
			out.NextCursor = &next
		}
		for _, r := range rows {
			var snap booking.Snapshot
			if err := json.Unmarshal(r.Snapshot, &snap); err != nil {
				return fmt.Errorf("decode snapshot of %s: %w", r.BookingID.String, err)
			}
			first, _, _ := strings.Cut(r.AttendeeName, " ")
			out.Items = append(out.Items, FailureView{
				NotificationID: r.ID, BookingID: r.BookingID.String, CustomerFirstName: first, CustomerPhone: nonEmpty(r.PhoneE164.String),
				Type: r.Type, ServiceName: snap.ServiceName, AppointmentStart: r.StartAt.Time.UTC(), FailedAt: r.FailedAt.Time.UTC(),
			})
		}
		return nil
	})
	return out, err
}
