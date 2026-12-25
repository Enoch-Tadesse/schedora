package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/domain/notify"
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/platform/push"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// deliveryLease hides a claimed delivery from other workers. It is longer than
// a push can take, so only a worker that died leaves one to be sent again; the
// tag then replaces the first copy on the device (AC-067).
const deliveryLease = 2 * time.Minute

// Notification button actions.
const (
	ActionApprove = "approve"
	ActionDecline = "decline"
)

// PushClient sends one message to one browser.
type PushClient interface {
	Send(ctx context.Context, s push.Subscription, payload []byte, o push.Options) (int, error)
}

// PusherDeps holds the dependencies of Pusher.
type PusherDeps struct {
	DB     *repository.DB
	Client PushClient
	Signer *push.Signer
	Logger *slog.Logger
	// APIBaseURL is where notification buttons lead.
	APIBaseURL string
}

// Pusher sends push deliveries that are due (S12-T04). The push service is
// called between transactions, never inside one.
type Pusher struct{ d PusherDeps }

// NewPusher returns a Pusher.
func NewPusher(d PusherDeps) *Pusher { return &Pusher{d: d} }

var workerScope = repository.Scope{Kind: repository.ScopeWorker}

// Claim takes up to limit deliveries that are due.
func (p *Pusher) Claim(ctx context.Context, limit int32) ([]string, error) {
	var ids []string
	err := p.d.DB.InTx(ctx, workerScope, func(ctx context.Context, tx pgx.Tx) (err error) {
		now := p.d.DB.Clock().Now()
		ids, err = repository.Queries(tx).ClaimDueDeliveries(ctx, sqlcgen.ClaimDueDeliveriesParams{
			Now: repository.Timestamptz(now), LeaseUntil: repository.Timestamptz(now.Add(deliveryLease)), RowLimit: limit,
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("claim push deliveries: %w", err)
	}
	return ids, nil
}

// parcel is a delivery ready to be sent, or the reason it is not.
type parcel struct {
	row     sqlcgen.GetDeliveryRow
	sub     push.Subscription
	payload []byte
	options push.Options
	drop    notify.Outcome // set when nothing must be sent
}

// Deliver sends one claimed delivery and records what came of it.
func (p *Pusher) Deliver(ctx context.Context, deliveryID string) error {
	var pc parcel
	err := p.d.DB.InTx(ctx, workerScope, func(ctx context.Context, tx pgx.Tx) (err error) {
		pc, err = p.prepare(ctx, tx, deliveryID)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // answered in the meantime
	}
	if err != nil {
		return fmt.Errorf("prepare push %s: %w", deliveryID, err)
	}
	if pc.drop != "" {
		return p.record(ctx, pc.row, pc.drop, nil, 0)
	}
	status, sendErr := p.d.Client.Send(ctx, pc.sub, pc.payload, pc.options)
	if sendErr != nil && ctx.Err() != nil {
		return ctx.Err() // shutting down: the lease runs out and it is sent again
	}
	outcome, wait := notify.Classify(status, int(pc.row.Attempts)+1)
	if outcome == notify.Failed || outcome == notify.Retry {
		p.d.Logger.WarnContext(ctx, "push not accepted", "delivery_id", deliveryID, "status", status,
			"attempt", pc.row.Attempts+1, "outcome", string(outcome), "error", sendErr)
	}
	return p.record(context.WithoutCancel(ctx), pc.row, outcome, &status, wait)
}

func (p *Pusher) prepare(ctx context.Context, tx pgx.Tx, deliveryID string) (parcel, error) {
	q := repository.Queries(tx)
	row, err := q.GetDelivery(ctx, deliveryID)
	if err != nil {
		return parcel{}, err
	}
	pc := parcel{row: row, sub: push.Subscription{Endpoint: row.Endpoint, P256dh: row.P256dh, Auth: row.AuthSecret}}
	now := p.d.DB.Clock().Now()
	typ := notify.Type(row.Type)
	ttl := notify.TTL(typ, row.StartAt.Time, now)
	if row.SubscriptionGone {
		pc.drop = notify.Gone
		return pc, nil
	}
	if ttl < time.Second {
		pc.drop = notify.Failed
		return pc, nil
	}
	if row.BookingID.Valid && row.AggregateVersion.Valid {
		old, err := overtaken(ctx, q, row.BookingID.String, &row.AggregateVersion.Int32)
		if err != nil {
			return pc, err
		}
		if old {
			pc.drop = notify.Failed
			return pc, nil
		}
	}
	tag := row.NotificationID
	if row.BookingID.Valid {
		tag = row.BookingID.String + "-" + row.Type
	}
	msg := pushPayload{
		NotificationID: row.NotificationID, Title: row.Title, Body: row.Body, DeepLink: row.DeepLink, Tag: tag,
		ReceiptToken: p.d.Signer.Receipt(row.ID, now.Add(notify.ReceiptLifetime)),
	}
	if typ.IsReminder() {
		token, err := p.manageToken(ctx, q, row, now)
		if err != nil {
			return pc, err
		}
		if token != "" {
			msg.DeepLink = "/m/" + token
		}
	}
	if typ == notify.ApprovalRequest {
		if msg.Actions, err = p.actions(ctx, q, row, now); err != nil {
			return pc, err
		}
	}
	if pc.payload, err = json.Marshal(msg); err != nil {
		return pc, fmt.Errorf("encode payload: %w", err)
	}
	pc.options = push.Options{Topic: topic(tag), High: row.Urgent, TTL: ttl}
	return pc, nil
}

// pushPayload is the TSP §4.11 push payload.
type pushPayload struct {
	NotificationID string       `json:"notification_id"`
	Title          string       `json:"title"`
	Body           string       `json:"body"`
	DeepLink       string       `json:"deep_link"`
	Tag            string       `json:"tag"`
	ReceiptToken   string       `json:"receipt_token"`
	Actions        []pushAction `json:"actions,omitempty"`
}

type pushAction struct {
	Action string `json:"action"`
	Title  string `json:"title"`
	URL    string `json:"url"`
}

// topic shortens a tag to what the Topic header allows: 32 characters of the
// base64url alphabet.
func topic(tag string) string {
	sum := sha256.Sum256([]byte(tag))
	return base64.RawURLEncoding.EncodeToString(sum[:24])
}

// manageToken makes the reminder's manage link the booking's live one. Only
// its hash is stored; the inbox entry links to the booking page instead.
func (p *Pusher) manageToken(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.GetDeliveryRow, now time.Time) (string, error) {
	bookingID := row.BookingID.String
	b, err := q.LockBookingToken(ctx, bookingID)
	if err != nil {
		return "", fmt.Errorf("lock booking: %w", err)
	}
	if booking.Status(b.Status) != booking.Confirmed || !now.Before(b.StartAt.Time) {
		return "", nil
	}
	token := p.d.Signer.ManageToken(row.NotificationID)
	hash := auth.HashToken(token)
	known, err := q.HasManageToken(ctx, hash)
	if err != nil || known {
		return token, err
	}
	if err := q.ConsumeManageToken(ctx, sqlcgen.ConsumeManageTokenParams{BookingID: bookingID, Now: repository.Timestamptz(now)}); err != nil {
		return "", err
	}
	return token, q.InsertManageToken(ctx, sqlcgen.InsertManageTokenParams{
		ID: repository.MustUUIDBytes(id.NewUUIDBytes()), BookingID: bookingID, TokenHash: hash,
		Now: repository.Timestamptz(now), ExpiresAt: b.StartAt,
	})
}

// actions issues the single-use token behind Approve and Decline.
func (p *Pusher) actions(ctx context.Context, q *sqlcgen.Queries, row sqlcgen.GetDeliveryRow, now time.Time) ([]pushAction, error) {
	token, hash, err := auth.GenerateOpaqueToken()
	if err != nil {
		return nil, err
	}
	if err := q.InsertActionToken(ctx, sqlcgen.InsertActionTokenParams{
		ID: repository.MustUUIDBytes(id.NewUUIDBytes()), UserID: row.RecipientUserID, BookingID: row.BookingID.String,
		AllowedActions: []string{ActionApprove, ActionDecline}, ExpectedVersion: row.AggregateVersion.Int32,
		TokenHash: hash, ExpiresAt: repository.Timestamptz(now.Add(notify.ActionLifetime)),
	}); err != nil {
		return nil, fmt.Errorf("insert action token: %w", err)
	}
	url := strings.TrimRight(p.d.APIBaseURL, "/") + "/v1/notification-actions/" + token
	return []pushAction{{ActionApprove, "Approve", url}, {ActionDecline, "Decline", url}}, nil
}

// record stores the outcome of an attempt, or of a delivery dropped without
// one (status nil), and recomputes the notification.
func (p *Pusher) record(ctx context.Context, row sqlcgen.GetDeliveryRow, outcome notify.Outcome, status *int, wait time.Duration) error {
	return p.d.DB.InTx(ctx, workerScope, func(ctx context.Context, tx pgx.Tx) error {
		q := repository.Queries(tx)
		at := p.d.DB.Clock().Now()
		now := repository.Timestamptz(at)
		if err := q.LockNotification(ctx, row.NotificationID); err != nil {
			return err
		}
		attempts := row.Attempts
		if status != nil {
			attempts++
			attempt := sqlcgen.InsertPushAttemptParams{
				ID: id.New(id.PushAttempt), DeliveryID: row.ID, AttemptNo: attempts, Outcome: string(outcome), Now: now,
			}
			if *status > 0 {
				attempt.HttpStatus = pgtype.Int2{Int16: int16(*status), Valid: true} // #nosec G115 -- an HTTP status
			}
			if err := q.InsertPushAttempt(ctx, attempt); err != nil {
				return fmt.Errorf("insert push attempt: %w", err)
			}
		}
		params := sqlcgen.RecordDeliveryParams{ID: row.ID, Status: string(outcome), Attempts: attempts, Now: now}
		if outcome == notify.Retry {
			params.Status = "pending"
			params.NextAttemptAt = repository.Timestamptz(at.Add(wait))
		}
		if _, err := q.RecordDelivery(ctx, params); err != nil {
			return fmt.Errorf("record push delivery: %w", err)
		}
		switch outcome {
		case notify.Accepted:
			if err := q.MarkSubscriptionUsed(ctx, sqlcgen.MarkSubscriptionUsedParams{ID: row.SubscriptionID, Now: now}); err != nil {
				return err
			}
		case notify.Gone:
			if err := q.DeleteGoneSubscription(ctx, sqlcgen.DeleteGoneSubscriptionParams{ID: row.SubscriptionID, Now: now}); err != nil {
				return err
			}
		}
		_, err := q.RollUpDeliveries(ctx, sqlcgen.RollUpDeliveriesParams{ID: row.NotificationID, Now: now})
		return err
	})
}
