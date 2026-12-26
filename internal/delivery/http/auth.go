package http

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	domainauth "github.com/schedora/schedora/internal/domain/auth"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/cursor"
	"github.com/schedora/schedora/internal/platform/ratelimit"
	"github.com/schedora/schedora/internal/usecase"
)

const (
	accessCookieName  = "sch_at"
	refreshCookieName = "sch_rt"
	refreshCookiePath = "/v1/auth/refresh"
)

// Principal represents the authenticated caller extracted from sch_at.
type Principal struct {
	UserID        string
	SessionID     string
	Role          string
	MFAVerifiedAt *time.Time
}

const principalKey ctxKey = 1

// PrincipalFrom returns the authenticated Principal stored by OptionalAuthenticate.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey).(Principal)
	return p, ok
}

// OptionalAuthenticate validates sch_at when present and stores the Principal
// in request context. Missing or invalid cookies are ignored here and enforced
// by protected routes.
func OptionalAuthenticate(jwtMgr *auth.JWTManager, clk clock.Clock, touch func(context.Context, string)) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if jwtMgr == nil {
				next.ServeHTTP(w, r)
				return
			}
			c, err := r.Cookie(accessCookieName)
			if err != nil || c.Value == "" {
				next.ServeHTTP(w, r)
				return
			}
			now := time.Now().UTC()
			if clk != nil {
				now = clk.Now()
			}
			claims, err := jwtMgr.VerifyAccess(c.Value, now)
			if err != nil {
				next.ServeHTTP(w, r)
				return
			}
			p := Principal{
				UserID:        claims.Sub,
				SessionID:     claims.Sid,
				Role:          claims.Role,
				MFAVerifiedAt: claims.MFATime(),
			}
			if touch != nil {
				touch(r.Context(), p.UserID)
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey, p)))
		})
	}
}

// RequireAuth rejects unauthenticated requests with 401 UNAUTHENTICATED.
func RequireAuth(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := PrincipalFrom(r.Context()); !ok {
				WriteError(w, r, logger, errs.New(errs.Unauthenticated))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireMFA enforces a TOTP verification within the last 12 hours (S02-T08).
// Returns 401 MFA_REQUIRED with details.enrolled so clients route to AUTH-03 or AUTH-04.
func RequireMFA(authSvc *usecase.AuthService, clk clock.Clock, logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := PrincipalFrom(r.Context())
			if !ok {
				WriteError(w, r, logger, errs.New(errs.Unauthenticated))
				return
			}
			now := time.Now().UTC()
			if clk != nil {
				now = clk.Now()
			}
			if domainauth.IsMFAFresh(p.MFAVerifiedAt, now) {
				next.ServeHTTP(w, r)
				return
			}
			enrolled := false
			if authSvc != nil {
				var err error
				enrolled, err = authSvc.IsTOTPEnrolled(r.Context(), p.UserID)
				if err != nil {
					WriteError(w, r, logger, err)
					return
				}
			}
			WriteError(w, r, logger, errs.New(errs.MFARequired).WithDetails(map[string]any{
				"enrolled": enrolled,
			}))
		})
	}
}

// AuthRateLimits returns the S02 rate limits from TSP §6.3.
func AuthRateLimits() RouteLimits { return AuthRateLimitsWithSignin(10) }

// AuthRateLimitsWithSignin is AuthRateLimits with another per-IP sign-in
// limit per minute; only local stacks pass anything but 10.
func AuthRateLimitsWithSignin(signinPerMinute int) RouteLimits {
	sessionSubject := func(r *http.Request) string {
		if p, ok := PrincipalFrom(r.Context()); ok && p.SessionID != "" {
			return p.SessionID
		}
		return ClientIP(r)
	}
	userSubject := func(r *http.Request) string {
		if p, ok := PrincipalFrom(r.Context()); ok && p.UserID != "" {
			return p.UserID
		}
		return ClientIP(r)
	}
	return RouteLimits{
		"GET /v1/auth/{idp}/start": {
			Limit: ratelimit.Limit{Name: "auth_signin", Capacity: signinPerMinute, Window: time.Minute},
		},
		"GET /v1/auth/{idp}/callback": {
			Limit: ratelimit.Limit{Name: "auth_signin", Capacity: signinPerMinute, Window: time.Minute},
		},
		"POST /v1/auth/demo": {
			Limit: ratelimit.Limit{Name: "auth_signin", Capacity: signinPerMinute, Window: time.Minute},
		},
		"POST /v1/auth/totp/verify": {
			Limit:   ratelimit.Limit{Name: "totp_verify", Capacity: 5, Window: 5 * time.Minute},
			Subject: sessionSubject,
		},
		"POST /v1/auth/totp/recover": {
			Limit:   ratelimit.Limit{Name: "totp_recover", Capacity: 5, Window: time.Hour},
			Subject: userSubject,
		},
	}
}

func (s *Server) requireAuthService(w http.ResponseWriter, r *http.Request) bool {
	if s.auth == nil {
		WriteError(w, r, s.logger, errs.New(errs.ServiceUnavailable))
		return false
	}
	return true
}

func (s *Server) requirePrincipal(w http.ResponseWriter, r *http.Request) (Principal, bool) {
	p, ok := PrincipalFrom(r.Context())
	if !ok {
		WriteError(w, r, s.logger, errs.New(errs.Unauthenticated))
		return Principal{}, false
	}
	return p, true
}

// StartAuth handles GET /v1/auth/{idp}/start.
func (s *Server) StartAuth(w http.ResponseWriter, r *http.Request, idp StartAuthParamsIdp, params StartAuthParams) {
	if !s.requireAuthService(w, r) {
		return
	}
	prov, ok := domainauth.ParseProvider(string(idp))
	if !ok {
		WriteError(w, r, s.logger, errs.New(errs.ValidationFailed).WithDetails(map[string]any{
			"fields": map[string]string{"idp": "must be telegram or google"},
		}))
		return
	}
	returnTo := ""
	if params.ReturnTo != nil {
		returnTo = *params.ReturnTo
	}
	authURL, err := s.auth.StartAuth(r.Context(), prov, s.callbackBase(r), returnTo)
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	http.Redirect(w, r, authURL, http.StatusFound)
}

// AuthCallback handles GET /v1/auth/{idp}/callback.
func (s *Server) AuthCallback(w http.ResponseWriter, r *http.Request, idp AuthCallbackParamsIdp, params AuthCallbackParams) {
	if !s.requireAuthService(w, r) {
		return
	}
	prov, ok := domainauth.ParseProvider(string(idp))
	if !ok {
		WriteError(w, r, s.logger, errs.New(errs.ValidationFailed).WithDetails(map[string]any{
			"fields": map[string]string{"idp": "must be telegram or google"},
		}))
		return
	}
	in := usecase.CallbackInput{
		Provider:     prov,
		CallbackBase: s.callbackBase(r),
		Code:         derefString(params.Code),
		State:        derefString(params.State),
		OIDCError:    derefString(params.Error),
		RemoteIP:     ClientIP(r),
		UserAgent:    r.UserAgent(),
	}
	res, err := s.auth.HandleCallback(r.Context(), in)
	if err != nil {
		if wantsHTML(r) {
			s.redirectCallbackError(w, r, err)
			return
		}
		WriteError(w, r, s.logger, err)
		return
	}
	if !res.LinkMode {
		setSessionCookies(w, res.Tokens, s.cookieSecure)
	}
	if wantsHTML(r) {
		target := "/auth/callback?return_to=" + url.QueryEscape(res.ReturnTo)
		if res.LinkMode {
			target += "&mode=link"
		}
		http.Redirect(w, r, s.webURL(r, target), http.StatusFound)
		return
	}
	http.Redirect(w, r, s.webURL(r, res.ReturnTo), http.StatusFound)
}

func (s *Server) redirectCallbackError(w http.ResponseWriter, r *http.Request, err error) {
	code := string(errs.OAuthStateInvalid)
	if de, ok := errs.As(err); ok {
		if de.Details != nil {
			if cancelled, _ := de.Details["cancelled"].(bool); cancelled {
				code = "cancelled"
			} else {
				code = string(de.Code)
			}
		} else {
			code = string(de.Code)
		}
	}
	http.Redirect(w, r, s.webURL(r, "/auth/callback?error="+url.QueryEscape(code)), http.StatusFound)
}

// ListDemoAccounts handles GET /v1/auth/demo.
func (s *Server) ListDemoAccounts(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuthService(w, r) {
		return
	}
	accounts, err := s.auth.DemoAccounts(r.Context())
	s.respond(w, r, http.StatusOK, map[string]any{"items": accounts}, err)
}

// SignInDemo handles POST /v1/auth/demo.
func (s *Server) SignInDemo(w http.ResponseWriter, r *http.Request, _ SignInDemoParams) {
	if !s.requireAuthService(w, r) {
		return
	}
	var b DemoSignInRequest
	if !s.decodeJSON(w, r, &b) {
		return
	}
	tokens, err := s.auth.SignInDemo(r.Context(), b.Account, ClientIP(r), r.UserAgent())
	if err == nil {
		setSessionCookies(w, tokens, s.cookieSecure)
	}
	s.respond(w, r, http.StatusOK, struct{}{}, err)
}

// RefreshAuth handles POST /v1/auth/refresh.
func (s *Server) RefreshAuth(w http.ResponseWriter, r *http.Request, _ RefreshAuthParams) {
	if !s.requireAuthService(w, r) {
		return
	}
	c, err := r.Cookie(refreshCookieName)
	if err != nil || c.Value == "" {
		WriteError(w, r, s.logger, errs.New(errs.Unauthenticated))
		return
	}
	pair, err := s.auth.Refresh(r.Context(), c.Value)
	if err != nil {
		if de, ok := errs.As(err); ok && de.Code == errs.SessionRevoked {
			clearSessionCookies(w, s.cookieSecure)
		}
		WriteError(w, r, s.logger, err)
		return
	}
	setSessionCookies(w, pair, s.cookieSecure)
	WriteSuccess(w, r, s.logger, http.StatusOK, RefreshData{ExpiresAt: pair.ExpiresAt})
}

// LogoutAuth handles POST /v1/auth/logout.
func (s *Server) LogoutAuth(w http.ResponseWriter, r *http.Request, _ LogoutAuthParams) {
	if !s.requireAuthService(w, r) {
		return
	}
	p, ok := s.requirePrincipal(w, r)
	if !ok {
		return
	}
	if err := s.auth.Logout(r.Context(), p.UserID, p.SessionID); err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	clearSessionCookies(w, s.cookieSecure)
	WriteSuccess(w, r, s.logger, http.StatusOK, map[string]any{})
}

// EnrollTOTP handles POST /v1/auth/totp/enroll.
func (s *Server) EnrollTOTP(w http.ResponseWriter, r *http.Request, _ EnrollTOTPParams) {
	if !s.requireAuthService(w, r) {
		return
	}
	p, ok := s.requirePrincipal(w, r)
	if !ok {
		return
	}
	res, err := s.auth.EnrollTOTP(r.Context(), p.UserID)
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	WriteSuccess(w, r, s.logger, http.StatusOK, res)
}

// VerifyTOTP handles POST /v1/auth/totp/verify.
func (s *Server) VerifyTOTP(w http.ResponseWriter, r *http.Request, _ VerifyTOTPParams) {
	if !s.requireAuthService(w, r) {
		return
	}
	p, ok := s.requirePrincipal(w, r)
	if !ok {
		return
	}
	var req TOTPVerifyRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.auth.VerifyTOTP(r.Context(), p.UserID, p.SessionID, req.Code)
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	setAccessCookie(w, res.AccessToken, s.cookieSecure)
	WriteSuccess(w, r, s.logger, http.StatusOK, TOTPVerifyData{
		MfaVerifiedAt: res.MFAVerifiedAt,
		RecoveryCodes: toRecoverySlicePtr(res.RecoveryCodes),
	})
}

// RecoverTOTP handles POST /v1/auth/totp/recover.
func (s *Server) RecoverTOTP(w http.ResponseWriter, r *http.Request, _ RecoverTOTPParams) {
	if !s.requireAuthService(w, r) {
		return
	}
	p, ok := s.requirePrincipal(w, r)
	if !ok {
		return
	}
	var req TOTPRecoverRequest
	if !s.decodeJSON(w, r, &req) {
		return
	}
	res, err := s.auth.RecoverTOTP(r.Context(), p.UserID, p.SessionID, req.RecoveryCode)
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	setAccessCookie(w, res.AccessToken, s.cookieSecure)
	WriteSuccess(w, r, s.logger, http.StatusOK, TOTPRecoverData{
		MfaVerifiedAt:  res.MFAVerifiedAt,
		RemainingCodes: res.RemainingCodes,
	})
}

// RegenerateRecoveryCodes handles POST /v1/auth/totp/recovery-codes.
func (s *Server) RegenerateRecoveryCodes(w http.ResponseWriter, r *http.Request, _ RegenerateRecoveryCodesParams) {
	if !s.requireAuthService(w, r) {
		return
	}
	p, ok := s.requirePrincipal(w, r)
	if !ok {
		return
	}
	codes, err := s.auth.RegenerateRecoveryCodes(r.Context(), p.UserID, p.MFAVerifiedAt)
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	WriteSuccess(w, r, s.logger, http.StatusCreated, RecoveryCodesData{RecoveryCodes: codes})
}

// GetMe handles GET /v1/me.
func (s *Server) GetMe(w http.ResponseWriter, r *http.Request) {
	if !s.requireAuthService(w, r) {
		return
	}
	p, ok := s.requirePrincipal(w, r)
	if !ok {
		return
	}
	u, err := s.auth.GetMe(r.Context(), p.UserID)
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	WriteSuccess(w, r, s.logger, http.StatusOK, u)
}

// PatchMe handles PATCH /v1/me.
func (s *Server) PatchMe(w http.ResponseWriter, r *http.Request, _ PatchMeParams) {
	if !s.requireAuthService(w, r) {
		return
	}
	p, ok := s.requirePrincipal(w, r)
	if !ok {
		return
	}
	body, ok := s.readBody(w, r)
	if !ok {
		return
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		WriteError(w, r, s.logger, errs.New(errs.ValidationFailed))
		return
	}
	var req UpdateMeRequest
	if err := json.Unmarshal(body, &req); err != nil {
		WriteError(w, r, s.logger, errs.New(errs.ValidationFailed))
		return
	}
	_, phoneSet := raw["phone_e164"]
	u, err := s.auth.UpdateMe(r.Context(), p.UserID, usecase.UpdateMeInput{
		DisplayName:    req.DisplayName,
		PhoneSet:       phoneSet,
		PhoneE164:      req.PhoneE164,
		MarketingOptIn: req.MarketingOptIn,
	})
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	WriteSuccess(w, r, s.logger, http.StatusOK, u)
}

// ListMySessions handles GET /v1/me/sessions.
func (s *Server) ListMySessions(w http.ResponseWriter, r *http.Request, params ListMySessionsParams) {
	if !s.requireAuthService(w, r) {
		return
	}
	p, ok := s.requirePrincipal(w, r)
	if !ok {
		return
	}
	limit := cursor.DefaultLimit
	if params.Limit != nil {
		limit = min(max(*params.Limit, 1), cursor.MaxLimit)
	}
	page, err := s.auth.ListSessions(r.Context(), p.UserID, p.SessionID, derefString(params.Cursor), limit)
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	WriteSuccess(w, r, s.logger, http.StatusOK, page)
}

// RevokeMySession handles DELETE /v1/me/sessions/{session_id}.
func (s *Server) RevokeMySession(w http.ResponseWriter, r *http.Request, sessionId openapi_types.UUID, _ RevokeMySessionParams) {
	if !s.requireAuthService(w, r) {
		return
	}
	p, ok := s.requirePrincipal(w, r)
	if !ok {
		return
	}
	sidStr := sessionId.String()
	if err := s.auth.RevokeSession(r.Context(), p.UserID, sidStr); err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	if sidStr == p.SessionID {
		clearSessionCookies(w, s.cookieSecure)
	}
	WriteSuccess(w, r, s.logger, http.StatusOK, map[string]any{})
}

// LinkIdentity handles GET /v1/me/identities/{idp}/link.
func (s *Server) LinkIdentity(w http.ResponseWriter, r *http.Request, idp LinkIdentityParamsIdp, params LinkIdentityParams) {
	if !s.requireAuthService(w, r) {
		return
	}
	p, ok := s.requirePrincipal(w, r)
	if !ok {
		return
	}
	prov, ok := domainauth.ParseProvider(string(idp))
	if !ok {
		WriteError(w, r, s.logger, errs.New(errs.ValidationFailed).WithDetails(map[string]any{
			"fields": map[string]string{"idp": "must be telegram or google"},
		}))
		return
	}
	authURL, err := s.auth.StartLink(r.Context(), p.UserID, prov, s.callbackBase(r), derefString(params.ReturnTo))
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	http.Redirect(w, r, authURL, http.StatusFound)
}

// UnlinkIdentity handles DELETE /v1/me/identities/{identity_id}.
func (s *Server) UnlinkIdentity(w http.ResponseWriter, r *http.Request, identityId string, _ UnlinkIdentityParams) {
	if !s.requireAuthService(w, r) {
		return
	}
	p, ok := s.requirePrincipal(w, r)
	if !ok {
		return
	}
	if err := s.auth.UnlinkIdentity(r.Context(), p.UserID, identityId); err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	WriteSuccess(w, r, s.logger, http.StatusOK, map[string]any{})
}

func (s *Server) readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if IsBodyTooLarge(err) {
			WriteError(w, r, s.logger, errs.New(errs.PayloadTooLarge))
			return nil, false
		}
		WriteError(w, r, s.logger, errs.New(errs.ValidationFailed))
		return nil, false
	}
	return body, true
}

func (s *Server) decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	body, ok := s.readBody(w, r)
	if !ok {
		return false
	}
	if err := json.Unmarshal(body, dst); err != nil {
		WriteError(w, r, s.logger, errs.New(errs.ValidationFailed))
		return false
	}
	return true
}

func setSessionCookies(w http.ResponseWriter, pair usecase.TokenPair, secure bool) {
	setAccessCookie(w, pair.AccessToken, secure)
	// #nosec G124 -- Secure flag comes from config (true outside local development).
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookieName,
		Value:    pair.RefreshToken,
		Path:     refreshCookiePath,
		MaxAge:   int(domainauth.RefreshTokenTTL.Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func setAccessCookie(w http.ResponseWriter, accessToken string, secure bool) {
	// #nosec G124 -- Secure flag comes from config (true outside local development).
	http.SetCookie(w, &http.Cookie{
		Name:     accessCookieName,
		Value:    accessToken,
		Path:     "/",
		MaxAge:   int(domainauth.AccessTokenTTL.Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func clearSessionCookies(w http.ResponseWriter, secure bool) {
	// #nosec G124 -- Secure flag comes from config (true outside local development).
	http.SetCookie(w, &http.Cookie{
		Name:     accessCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
	// #nosec G124 -- Secure flag comes from config (true outside local development).
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookieName,
		Value:    "",
		Path:     refreshCookiePath,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func wantsHTML(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

func (s *Server) webURL(r *http.Request, path string) string {
	if !s.cookieSecure && r != nil && isLoopbackHost(r.Host) {
		return path
	}
	if s.webBaseURL == "" {
		return path
	}
	return s.webBaseURL + path
}

func (s *Server) callbackBase(r *http.Request) string {
	if !s.cookieSecure && r != nil && isLoopbackHost(r.Host) {
		return "http://" + r.Host
	}
	return ""
}

func isLoopbackHost(hostPort string) bool {
	if hostPort == "" {
		return false
	}
	host := hostPort
	if h, _, err := net.SplitHostPort(hostPort); err == nil {
		host = h
	}
	return host == "localhost" || host == "127.0.0.1"
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func toRecoverySlicePtr(s []string) *[]string {
	if len(s) == 0 {
		return nil
	}
	cp := append([]string(nil), s...)
	return &cp
}
