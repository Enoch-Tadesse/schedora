package http

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/ratelimit"
	"github.com/schedora/schedora/internal/usecase"
)

// Inbox, devices, receipts and notification buttons (TSP §4.11).

// NotificationRateLimits limits receipts per address (TSP §6.3).
func NotificationRateLimits() RouteLimits {
	return RouteLimits{
		"POST /v1/push-receipts": {Limit: ratelimit.Limit{Name: "push_receipt", Capacity: 300, Window: time.Minute}},
		// Guessing tokens is counted per address; answers per account below.
		"POST /v1/notification-actions/{token}": {Limit: ratelimit.Limit{Name: "notification_action_ip", Capacity: 120, Window: time.Minute}},
	}
}

var notificationActionLimit = ratelimit.Limit{Name: "notification_action", Capacity: 30, Window: time.Minute}

func (s *Server) requireNotifications(w http.ResponseWriter, r *http.Request) bool {
	if s.notifications == nil {
		WriteError(w, r, s.logger, errs.New(errs.ServiceUnavailable))
		return false
	}
	return true
}

func (s *Server) notificationCaller(w http.ResponseWriter, r *http.Request) (usecase.Caller, bool) {
	if !s.requireNotifications(w, r) {
		return usecase.Caller{}, false
	}
	return s.bookingCaller(w, r)
}

func (s *Server) decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		if IsBodyTooLarge(err) {
			WriteError(w, r, s.logger, errs.New(errs.PayloadTooLarge))
		} else {
			WriteError(w, r, s.logger, errs.New(errs.ValidationFailed).Wrap(err))
		}
		return false
	}
	return true
}

// ListNotifications handles GET /v1/me/notifications.
func (s *Server) ListNotifications(w http.ResponseWriter, r *http.Request, params ListNotificationsParams) {
	c, ok := s.notificationCaller(w, r)
	if !ok {
		return
	}
	cursor, limit, ok := s.pageParams(w, r, params.Cursor, params.Limit)
	if !ok {
		return
	}
	out, err := s.notifications.List(r.Context(), c.UserID, params.UnreadOnly != nil && *params.UnreadOnly, cursor, limit)
	s.respond(w, r, http.StatusOK, out, err)
}

// ReadNotification handles POST /v1/me/notifications/{notification_id}/read.
func (s *Server) ReadNotification(w http.ResponseWriter, r *http.Request, notificationID string, _ ReadNotificationParams) {
	if c, ok := s.notificationCaller(w, r); ok {
		s.respond(w, r, http.StatusOK, struct{}{}, s.notifications.MarkRead(r.Context(), c.UserID, notificationID))
	}
}

// ReadAllNotifications handles POST /v1/me/notifications/read-all.
func (s *Server) ReadAllNotifications(w http.ResponseWriter, r *http.Request, _ ReadAllNotificationsParams) {
	if c, ok := s.notificationCaller(w, r); ok {
		out, err := s.notifications.MarkAllRead(r.Context(), c.UserID)
		s.respond(w, r, http.StatusOK, out, err)
	}
}

// GetVapidPublicKey handles GET /v1/push/vapid-public-key.
func (s *Server) GetVapidPublicKey(w http.ResponseWriter, r *http.Request) {
	if s.requireNotifications(w, r) {
		s.respond(w, r, http.StatusOK, s.notifications.PublicKey(), nil)
	}
}

// CreatePushSubscription handles POST /v1/me/push-subscriptions.
func (s *Server) CreatePushSubscription(w http.ResponseWriter, r *http.Request, _ CreatePushSubscriptionParams) {
	c, ok := s.notificationCaller(w, r)
	if !ok {
		return
	}
	var b CreatePushSubscriptionRequest
	if !s.decode(w, r, &b) {
		return
	}
	p, _ := PrincipalFrom(r.Context())
	out, created, err := s.notifications.Subscribe(r.Context(), c.UserID, usecase.SubscribeRequest{
		SessionID: p.SessionID, Endpoint: b.Endpoint, P256dh: b.Keys.P256dh, Auth: b.Keys.Auth, Platform: string(b.Platform),
	})
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	s.respond(w, r, status, out, err)
}

// DeletePushSubscription handles DELETE /v1/me/push-subscriptions/{subscription_id}.
func (s *Server) DeletePushSubscription(w http.ResponseWriter, r *http.Request, subscriptionID string, _ DeletePushSubscriptionParams) {
	if c, ok := s.notificationCaller(w, r); ok {
		s.respond(w, r, http.StatusOK, struct{}{}, s.notifications.Unsubscribe(r.Context(), c.UserID, subscriptionID))
	}
}

// CreatePushReceipt handles POST /v1/push-receipts. The token is the only
// credential, and its validity is never revealed.
func (s *Server) CreatePushReceipt(w http.ResponseWriter, r *http.Request, _ CreatePushReceiptParams) {
	var b PushReceiptRequest
	if !s.requireNotifications(w, r) || !s.decode(w, r, &b) {
		return
	}
	s.respond(w, r, http.StatusAccepted, struct{}{}, s.notifications.Receipt(r.Context(), b.ReceiptToken))
}

// RunNotificationAction handles POST /v1/notification-actions/{token}.
func (s *Server) RunNotificationAction(w http.ResponseWriter, r *http.Request, token string, _ RunNotificationActionParams) {
	var b NotificationActionRequest
	if !s.requireNotifications(w, r) || !s.decode(w, r, &b) {
		return
	}
	a, err := s.notifications.ResolveAction(r.Context(), token)
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	if s.limiter != nil && !allow(w, r, s.limiter, notificationActionLimit, a.UserID(), s.logger) {
		return
	}
	out, err := s.notifications.Act(r.Context(), a, string(b.Action), RequestIDFrom(r.Context()))
	s.respond(w, r, http.StatusOK, out, err)
}

// ListNotificationFailures handles GET /v1/providers/{provider_id}/notification-failures.
func (s *Server) ListNotificationFailures(w http.ResponseWriter, r *http.Request, providerID string, params ListNotificationFailuresParams) {
	c, ok := s.notificationCaller(w, r)
	if !ok {
		return
	}
	cursor, limit, ok := s.pageParams(w, r, params.Cursor, params.Limit)
	if !ok {
		return
	}
	out, err := s.notifications.Failures(r.Context(), c, providerID, cursor, limit)
	s.respond(w, r, http.StatusOK, out, err)
}
