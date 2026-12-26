package usecase

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	domainauth "github.com/schedora/schedora/internal/domain/auth"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/cursor"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/platform/oidc"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// OIDCExchanger abstracts OIDC start and code exchange for AuthService.
type OIDCExchanger interface {
	Start(ctx context.Context, p domainauth.Provider, redirectURL string) (oidc.StartResult, error)
	Exchange(ctx context.Context, p domainauth.Provider, redirectURL, code, codeVerifier, expectedNonce string) (oidc.Claims, error)
}

// AuthDeps holds the dependencies required by AuthService.
type AuthDeps struct {
	DB               *repository.DB
	Clock            clock.Clock
	Logger           *slog.Logger
	OIDC             OIDCExchanger
	JWT              *auth.JWTManager
	Cursors          *cursor.Signer
	Outbox           *repository.OutboxWriter
	TOTPEncKey       []byte
	TombstoneHMACKey []byte
	APIBaseURL       string
	// DemoSignIn offers the demo accounts to anyone; never next to real data.
	DemoSignIn bool
}

// AuthService orchestrates sign-in, session rotation, identity linking, TOTP,
// and account self-service operations (TSP §4.2, §5.1).
type AuthService struct {
	d AuthDeps
}

// NewAuthService constructs an AuthService.
func NewAuthService(d AuthDeps) *AuthService {
	if d.Logger == nil {
		d.Logger = slog.New(slog.DiscardHandler)
	}
	if d.Outbox == nil {
		d.Outbox = repository.NewOutboxWriter(d.Clock)
	}
	return &AuthService{d: d}
}

// TokenPair holds issued access and refresh cookies along with their expiry.
type TokenPair struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    time.Time
}

// TombstoneDetection records carried strikes detected on first sign-in
// (S02-AC5); restoreStrikes writes them to the new account.
type TombstoneDetection struct {
	Matched        bool
	ActiveStrikes  int
	WasUnderReview bool
	LatestExpiry   *time.Time
}

// CallbackInput holds inputs for GET /v1/auth/{idp}/callback.
type CallbackInput struct {
	Provider     domainauth.Provider
	CallbackBase string
	Code         string
	State        string
	OIDCError    string
	RemoteIP     string
	UserAgent    string
}

// CallbackResult holds the outcome of a successful OIDC callback.
type CallbackResult struct {
	ReturnTo       string
	LinkMode       bool
	Tokens         TokenPair
	TombstoneMatch TombstoneDetection
	NewDeviceAlert bool
}

// LinkedIdentityView represents one linked OIDC identity on UserView.
type LinkedIdentityView struct {
	ID       string    `json:"id"`
	IDP      string    `json:"idp"`
	LinkedAt time.Time `json:"linked_at"`
}

// UserView is the TSP §4.2 User representation.
type UserView struct {
	ID             string               `json:"id"`
	DisplayName    string               `json:"display_name"`
	PhoneE164      *string              `json:"phone_e164"`
	PhoneVerified  bool                 `json:"phone_verified"`
	Email          *string              `json:"email"`
	EmailVerified  bool                 `json:"email_verified"`
	PlatformRole   string               `json:"platform_role"`
	AccountStatus  string               `json:"account_status"`
	TOTPEnrolled   bool                 `json:"totp_enrolled"`
	MarketingOptIn bool                 `json:"marketing_opt_in"`
	Identities     []LinkedIdentityView `json:"identities"`
	CreatedAt      time.Time            `json:"created_at"`
}

// SessionView is the TSP §4.2 Session representation.
type SessionView struct {
	ID          string    `json:"id"`
	DeviceLabel string    `json:"device_label"`
	IPPrefix    string    `json:"ip_prefix"`
	CreatedAt   time.Time `json:"created_at"`
	LastUsedAt  time.Time `json:"last_used_at"`
	Current     bool      `json:"current"`
}

// SessionsPage is a keyset-paginated page of SessionView.
type SessionsPage struct {
	Items      []SessionView `json:"items"`
	NextCursor *string       `json:"next_cursor"`
}

// TOTPEnrollResult is returned by EnrollTOTP.
type TOTPEnrollResult struct {
	OTPAuthURI   string `json:"otpauth_uri"`
	SecretBase32 string `json:"secret_base32"`
}

// TOTPVerifyResult is returned by VerifyTOTP.
type TOTPVerifyResult struct {
	MFAVerifiedAt time.Time `json:"mfa_verified_at"`
	RecoveryCodes []string  `json:"recovery_codes,omitempty"`
	AccessToken   string    `json:"-"`
}

// TOTPRecoverResult is returned by RecoverTOTP.
type TOTPRecoverResult struct {
	MFAVerifiedAt  time.Time `json:"mfa_verified_at"`
	RemainingCodes int       `json:"remaining_codes"`
	AccessToken    string    `json:"-"`
}

// UpdateMeInput contains optional profile updates for PATCH /v1/me.
type UpdateMeInput struct {
	DisplayName    *string
	PhoneSet       bool
	PhoneE164      *string
	MarketingOptIn *bool
}

func (s *AuthService) callbackURL(p domainauth.Provider, overrideBase string) string {
	base := overrideBase
	if base == "" {
		base = s.d.APIBaseURL
	}
	return base + "/v1/auth/" + string(p) + "/callback"
}

// StartAuth initiates an OIDC login flow and returns the provider authorization URL.
func (s *AuthService) StartAuth(ctx context.Context, p domainauth.Provider, callbackBase, returnTo string) (string, error) {
	return s.startOIDCFlow(ctx, p, callbackBase, returnTo, "")
}

// StartLink initiates an OIDC link flow for an already signed-in user.
func (s *AuthService) StartLink(ctx context.Context, userID string, p domainauth.Provider, callbackBase, returnTo string) (string, error) {
	if returnTo == "" {
		returnTo = "/account"
	}
	if _, ok := domainauth.ValidateReturnTo(returnTo); !ok {
		return "", errs.New(errs.ValidationFailed).WithDetails(map[string]any{
			"fields": map[string]string{"return_to": "must be a relative path"},
		})
	}
	var alreadyLinked bool
	if err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := repository.Queries(tx).ListIdentitiesByUser(ctx, userID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.Provider == string(p) {
				alreadyLinked = true
				break
			}
		}
		return nil
	}); err != nil {
		return "", err
	}
	if alreadyLinked {
		return "", errs.New(errs.IdentityAlreadyLinked)
	}
	return s.startOIDCFlow(ctx, p, callbackBase, returnTo, userID)
}

func (s *AuthService) startOIDCFlow(ctx context.Context, p domainauth.Provider, callbackBase, returnTo, linkUserID string) (string, error) {
	safeReturn, ok := domainauth.ValidateReturnTo(returnTo)
	if !ok {
		return "", errs.New(errs.ValidationFailed).WithDetails(map[string]any{
			"fields": map[string]string{"return_to": "must be a relative path"},
		})
	}
	res, err := s.d.OIDC.Start(ctx, p, s.callbackURL(p, callbackBase))
	if err != nil {
		return "", errs.New(errs.ServiceUnavailable).Wrap(err)
	}
	now := s.d.Clock.Now()
	stateHash := auth.HashToken(res.State)
	if err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopePublic}, func(ctx context.Context, tx pgx.Tx) error {
		return repository.Queries(tx).InsertOIDCState(ctx, sqlcgen.InsertOIDCStateParams{
			StateHash:    stateHash,
			Provider:     string(p),
			Nonce:        res.Nonce,
			CodeVerifier: res.CodeVerifier,
			ReturnTo:     safeReturn,
			LinkUserID:   repository.OptionalText(linkUserID),
			ExpiresAt:    repository.Timestamptz(now.Add(domainauth.OIDCStateTTL)),
			CreatedAt:    repository.Timestamptz(now),
		})
	}); err != nil {
		return "", err
	}
	return res.AuthURL, nil
}

// HandleCallback verifies OIDC state, exchanges the code, validates nonce, and
// signs in or links the identity.
func (s *AuthService) HandleCallback(ctx context.Context, in CallbackInput) (CallbackResult, error) {
	if in.State == "" {
		return CallbackResult{}, errs.New(errs.OAuthStateInvalid)
	}
	now := s.d.Clock.Now()
	stateHash := auth.HashToken(in.State)

	var st sqlcgen.ConsumeOIDCStateRow
	if err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopePublic}, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		st, err = repository.Queries(tx).ConsumeOIDCState(ctx, sqlcgen.ConsumeOIDCStateParams{
			StateHash: stateHash,
			UsedAt:    repository.Timestamptz(now),
			Provider:  string(in.Provider),
		})
		return err
	}); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return CallbackResult{}, errs.New(errs.OAuthStateInvalid)
		}
		return CallbackResult{}, err
	}

	if in.OIDCError != "" {
		return CallbackResult{}, errs.New(errs.OAuthStateInvalid).
			WithMessage("Sign-in was cancelled.").
			WithDetails(map[string]any{"cancelled": true, "provider_error": in.OIDCError})
	}
	if in.Code == "" {
		return CallbackResult{}, errs.New(errs.ValidationFailed).WithDetails(map[string]any{
			"fields": map[string]string{"code": "required"},
		})
	}

	claims, err := s.d.OIDC.Exchange(ctx, in.Provider, s.callbackURL(in.Provider, in.CallbackBase), in.Code, st.CodeVerifier, st.Nonce)
	if err != nil {
		if errors.Is(err, oidc.ErrNonceMismatch) {
			return CallbackResult{}, errs.New(errs.OAuthStateInvalid).Wrap(err)
		}
		return CallbackResult{}, errs.New(errs.OAuthStateInvalid).Wrap(err)
	}

	if st.LinkUserID.Valid && st.LinkUserID.String != "" {
		if err := s.linkIdentity(ctx, st.LinkUserID.String, in.Provider, claims, now); err != nil {
			return CallbackResult{}, err
		}
		return CallbackResult{
			ReturnTo: st.ReturnTo,
			LinkMode: true,
		}, nil
	}

	return s.signInWithClaims(ctx, signIn{
		provider: in.Provider, claims: claims, returnTo: st.ReturnTo, remoteIP: in.RemoteIP, userAgent: in.UserAgent,
	}, now)
}

func (s *AuthService) linkIdentity(ctx context.Context, userID string, p domainauth.Provider, claims oidc.Claims, now time.Time) error {
	var existingOwner string
	if err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopePublic}, func(ctx context.Context, tx pgx.Tx) error {
		uid, err := repository.LookupIdentityUserID(ctx, tx, string(p), claims.Subject)
		if errors.Is(err, repository.ErrNotFound) {
			return nil
		}
		existingOwner = uid
		return err
	}); err != nil {
		return err
	}
	if existingOwner != "" && existingOwner != userID {
		return errs.New(errs.IdentityInUse)
	}
	if existingOwner == userID {
		return errs.New(errs.IdentityAlreadyLinked)
	}

	err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		q := repository.Queries(tx)
		rows, err := q.ListIdentitiesByUser(ctx, userID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.Provider == string(p) {
				return errs.New(errs.IdentityAlreadyLinked)
			}
		}
		if err := q.CreateIdentity(ctx, sqlcgen.CreateIdentityParams{
			ID:           id.New(id.Identity),
			UserID:       userID,
			Provider:     string(p),
			Subject:      claims.Subject,
			PhoneE164:    repository.OptionalText(claims.PhoneE164),
			Email:        repository.OptionalText(claims.Email),
			LastSignInAt: repository.Timestamptz(now),
		}); err != nil {
			return err
		}
		if p == domainauth.ProviderTelegram && claims.PhoneVerified && claims.PhoneE164 != "" {
			if err := q.UpdateUserLinkedTelegram(ctx, sqlcgen.UpdateUserLinkedTelegramParams{
				ID:        userID,
				PhoneE164: pgtype.Text{String: claims.PhoneE164, Valid: true},
				UpdatedAt: repository.Timestamptz(now),
			}); err != nil {
				return err
			}
			if err := q.SyncSelfAttendee(ctx, sqlcgen.SyncSelfAttendeeParams{
				UserID: userID, Now: repository.Timestamptz(now),
			}); err != nil {
				return err
			}
		}
		if p == domainauth.ProviderGoogle && claims.EmailVerified && claims.Email != "" {
			if err := q.UpdateUserLinkedGoogle(ctx, sqlcgen.UpdateUserLinkedGoogleParams{
				ID:        userID,
				Email:     pgtype.Text{String: claims.Email, Valid: true},
				UpdatedAt: repository.Timestamptz(now),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if c, ok := repository.IsKind(err, repository.KindUnique); ok && c == "identities_provider_subject_unique" {
		return errs.New(errs.IdentityInUse)
	}
	return err
}

// signIn is a proven identity and where it signs in from.
type signIn struct {
	provider            domainauth.Provider
	claims              oidc.Claims
	returnTo            string
	remoteIP, userAgent string
	// mfaVerified opens the session as already verified in two steps.
	mfaVerified bool
}

func (s *AuthService) signInWithClaims(ctx context.Context, in signIn, now time.Time) (CallbackResult, error) {
	p, claims := in.provider, in.claims
	var existingUserID string
	if err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopePublic}, func(ctx context.Context, tx pgx.Tx) error {
		uid, err := repository.LookupIdentityUserID(ctx, tx, string(p), claims.Subject)
		if errors.Is(err, repository.ErrNotFound) {
			return nil
		}
		existingUserID = uid
		return err
	}); err != nil {
		return CallbackResult{}, err
	}

	var tombstone TombstoneDetection
	userID := existingUserID
	isNewAccount := userID == ""
	if isNewAccount {
		userID = id.New(id.User)
		var err error
		tombstone, err = s.detectTombstone(ctx, p, claims, now)
		if err != nil {
			return CallbackResult{}, err
		}
	}

	rawRefresh, refreshHash, err := auth.GenerateOpaqueToken()
	if err != nil {
		return CallbackResult{}, err
	}
	sessionUUID := id.NewUUIDBytes()
	sessionIDStr := repository.MustUUIDBytes(sessionUUID).String()
	ipPrefix := domainauth.IPPrefix(in.remoteIP)
	deviceLabel := domainauth.DeviceLabel(in.userAgent)
	expiresAt := now.Add(domainauth.RefreshTokenTTL)

	var role string
	var newDeviceAlert bool

	err = s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		q := repository.Queries(tx)
		if isNewAccount {
			displayName, ok := domainauth.ValidateDisplayName(claims.DisplayName)
			if !ok {
				displayName = "Schedora user"
			}
			accountStatus := "active"
			if tombstone.WasUnderReview {
				accountStatus = "under_review"
			}
			role = "customer"
			if err := q.CreateUser(ctx, sqlcgen.CreateUserParams{
				ID:            userID,
				DisplayName:   displayName,
				PhoneE164:     repository.OptionalText(claims.PhoneE164),
				PhoneVerified: claims.PhoneVerified,
				Email:         repository.OptionalText(claims.Email),
				EmailVerified: claims.EmailVerified,
				PlatformRole:  role,
				AccountStatus: accountStatus,
				LastActiveAt:  repository.Timestamptz(now),
			}); err != nil {
				return err
			}
			if err := q.CreateIdentity(ctx, sqlcgen.CreateIdentityParams{
				ID:           id.New(id.Identity),
				UserID:       userID,
				Provider:     string(p),
				Subject:      claims.Subject,
				PhoneE164:    repository.OptionalText(claims.PhoneE164),
				Email:        repository.OptionalText(claims.Email),
				LastSignInAt: repository.Timestamptz(now),
			}); err != nil {
				return err
			}
			if err := q.CreateSelfAttendee(ctx, sqlcgen.CreateSelfAttendeeParams{
				ID:            id.New(id.AttendeeProfile),
				DisplayName:   displayName,
				PhoneE164:     repository.OptionalText(claims.PhoneE164),
				PhoneVerified: claims.PhoneVerified,
				OwnerUserID:   pgtype.Text{String: userID, Valid: true},
				Now:           repository.Timestamptz(now),
			}); err != nil {
				return err
			}
			if tombstone.Matched {
				if err := restoreStrikes(ctx, q, userID, tombstone, now); err != nil {
					return err
				}
				s.d.Logger.InfoContext(ctx, "identity tombstone matched on first sign-in",
					"user_id", userID, "active_strikes", tombstone.ActiveStrikes,
					"was_under_review", tombstone.WasUnderReview)
			}
		} else {
			u, err := q.GetUserByID(ctx, userID)
			if err != nil {
				return err
			}
			// OD-08: account with deletion requested or anonymized cannot sign in.
			if u.AccountStatus == "anonymized" || u.DeletionRequestedAt.Valid {
				return errs.New(errs.Unauthenticated).WithMessage("This account is closed.")
			}
			role = u.PlatformRole
			if err := q.TouchIdentitySignIn(ctx, sqlcgen.TouchIdentitySignInParams{
				Now:       repository.Timestamptz(now),
				PhoneE164: repository.OptionalText(claims.PhoneE164),
				Email:     repository.OptionalText(claims.Email),
				Provider:  string(p),
				Subject:   claims.Subject,
			}); err != nil {
				return err
			}
			if err := q.TouchUserLastActive(ctx, sqlcgen.TouchUserLastActiveParams{
				ID:           userID,
				LastActiveAt: repository.Timestamptz(now),
				// Always touch on explicit sign-in.
				LastActiveAt_2: repository.Timestamptz(now.Add(time.Second)),
			}); err != nil {
				return err
			}

			hadPrior, err := q.HasPriorSession(ctx, userID)
			if err != nil {
				return err
			}
			if hadPrior {
				seenDevice, err := q.HasRecentDeviceSession(ctx, sqlcgen.HasRecentDeviceSessionParams{
					UserID:      userID,
					DeviceLabel: deviceLabel,
					IpPrefix:    ipPrefix,
					CreatedAt:   repository.Timestamptz(now.Add(-domainauth.NewDeviceLookback)),
				})
				if err != nil {
					return err
				}
				if !seenDevice {
					newDeviceAlert = true
					if _, err := s.d.Outbox.Write(ctx, tx, "user", userID, nil, EventNewDevice, map[string]any{
						"user_id":      userID,
						"device_label": deviceLabel,
						"ip_prefix":    ipPrefix.String(),
						"occurred_at":  now.UTC().Format(time.RFC3339),
					}); err != nil {
						return err
					}
				}
			}
		}

		if err := q.CreateSession(ctx, sqlcgen.CreateSessionParams{
			ID:               repository.MustUUIDBytes(sessionUUID),
			UserID:           userID,
			RefreshTokenHash: refreshHash,
			DeviceLabel:      deviceLabel,
			IpPrefix:         ipPrefix,
			CreatedAt:        repository.Timestamptz(now),
			ExpiresAt:        repository.Timestamptz(expiresAt),
		}); err != nil || !in.mfaVerified {
			return err
		}
		return q.SetSessionMFAVerified(ctx, sqlcgen.SetSessionMFAVerifiedParams{
			ID: repository.MustUUIDBytes(sessionUUID), MfaVerifiedAt: repository.Timestamptz(now), UserID: userID,
		})
	})
	if err != nil {
		return CallbackResult{}, err
	}

	var mfaAt *time.Time
	if in.mfaVerified {
		mfaAt = &now
	}
	accessToken, err := s.d.JWT.SignAccess(userID, sessionIDStr, role, mfaAt, now)
	if err != nil {
		return CallbackResult{}, err
	}
	return CallbackResult{
		ReturnTo:       in.returnTo,
		TombstoneMatch: tombstone,
		NewDeviceAlert: newDeviceAlert,
		Tokens: TokenPair{
			AccessToken:  accessToken,
			RefreshToken: rawRefresh,
			ExpiresAt:    now.Add(domainauth.AccessTokenTTL),
		},
	}, nil
}

// restoreStrikes recreates the active strikes a deleted account carried, with
// their original expiry, so deleting an account cannot clear penalties.
func restoreStrikes(ctx context.Context, q *sqlcgen.Queries, userID string, t TombstoneDetection, now time.Time) error {
	if t.LatestExpiry == nil {
		return nil
	}
	for range t.ActiveStrikes {
		if err := q.InsertCarriedOverStrike(ctx, sqlcgen.InsertCarriedOverStrikeParams{
			ID:        id.New(id.Strike),
			UserID:    userID,
			ExpiresAt: repository.Timestamptz(*t.LatestExpiry),
			Now:       repository.Timestamptz(now),
		}); err != nil {
			return fmt.Errorf("restore carried-over strike: %w", err)
		}
	}
	return nil
}

func (s *AuthService) detectTombstone(ctx context.Context, p domainauth.Provider, claims oidc.Claims, now time.Time) (TombstoneDetection, error) {
	idHMAC := auth.ComputeHMAC(s.d.TombstoneHMACKey, auth.IdentityHMACValue(p, claims.Subject))
	var phoneHMAC []byte
	if p == domainauth.ProviderTelegram && claims.PhoneVerified && claims.PhoneE164 != "" {
		phoneHMAC = auth.ComputeHMAC(s.d.TombstoneHMACKey, claims.PhoneE164)
	}
	var matches []repository.TombstoneMatch
	if err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopePublic}, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		matches, err = repository.LookupTombstones(ctx, tx, idHMAC, phoneHMAC, now)
		return err
	}); err != nil {
		return TombstoneDetection{}, err
	}
	if len(matches) == 0 {
		return TombstoneDetection{}, nil
	}
	var out TombstoneDetection
	out.Matched = true
	for _, m := range matches {
		if int(m.ActiveStrikes) > out.ActiveStrikes {
			out.ActiveStrikes = int(m.ActiveStrikes)
		}
		if m.WasUnderReview {
			out.WasUnderReview = true
		}
		if out.LatestExpiry == nil || m.ExpiresAt.After(*out.LatestExpiry) {
			exp := m.ExpiresAt
			out.LatestExpiry = &exp
		}
	}
	return out, nil
}

// Refresh rotates the refresh token and returns a fresh TokenPair. Reusing an
// already-rotated refresh token revokes the entire session and returns SESSION_REVOKED.
func (s *AuthService) Refresh(ctx context.Context, rawRefreshToken string) (TokenPair, error) {
	if rawRefreshToken == "" {
		return TokenPair{}, errs.New(errs.Unauthenticated)
	}
	tokenHash := auth.HashToken(rawRefreshToken)

	var lookup repository.RefreshSessionLookup
	if err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopePublic}, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		lookup, err = repository.LookupSessionByRefreshHash(ctx, tx, tokenHash)
		return err
	}); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return TokenPair{}, errs.New(errs.Unauthenticated)
		}
		return TokenPair{}, err
	}

	now := s.d.Clock.Now()
	if lookup.MatchedPrevious {
		if err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: lookup.UserID}, func(ctx context.Context, tx pgx.Tx) error {
			_, err := repository.Queries(tx).RevokeSessionByID(ctx, sqlcgen.RevokeSessionByIDParams{
				ID:        lookup.SessionID,
				UserID:    lookup.UserID,
				RevokedAt: repository.Timestamptz(now),
			})
			if isNotFound(err) {
				return nil
			}
			return err
		}); err != nil {
			return TokenPair{}, err
		}
		return TokenPair{}, errs.New(errs.SessionRevoked)
	}

	newRawRefresh, newRefreshHash, err := auth.GenerateOpaqueToken()
	if err != nil {
		return TokenPair{}, err
	}

	var rotated sqlcgen.RotateSessionTokenRow
	var role string
	var revoked bool
	var expired bool

	if err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: lookup.UserID}, func(ctx context.Context, tx pgx.Tx) error {
		q := repository.Queries(tx)
		sess, err := q.GetSessionByID(ctx, lookup.SessionID)
		if err != nil {
			return err
		}
		if sess.RevokedAt.Valid {
			revoked = true
			return nil
		}
		if !sess.ExpiresAt.Time.After(now) {
			expired = true
			return nil
		}
		rotated, err = q.RotateSessionToken(ctx, sqlcgen.RotateSessionTokenParams{
			ID:               lookup.SessionID,
			RefreshTokenHash: newRefreshHash,
			LastUsedAt:       repository.Timestamptz(now),
		})
		if err != nil {
			return err
		}
		u, err := q.GetUserByID(ctx, lookup.UserID)
		if err != nil {
			return err
		}
		if u.AccountStatus == "anonymized" || u.DeletionRequestedAt.Valid {
			revoked = true
			return nil
		}
		role = u.PlatformRole
		return nil
	}); err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			return TokenPair{}, errs.New(errs.Unauthenticated)
		}
		return TokenPair{}, err
	}
	if revoked {
		return TokenPair{}, errs.New(errs.SessionRevoked)
	}
	if expired {
		return TokenPair{}, errs.New(errs.Unauthenticated)
	}

	var mfaAt *time.Time
	if rotated.MfaVerifiedAt.Valid {
		t := rotated.MfaVerifiedAt.Time.UTC()
		mfaAt = &t
	}
	accessToken, err := s.d.JWT.SignAccess(lookup.UserID, rotated.ID.String(), role, mfaAt, now)
	if err != nil {
		return TokenPair{}, err
	}
	return TokenPair{
		AccessToken:  accessToken,
		RefreshToken: newRawRefresh,
		ExpiresAt:    now.Add(domainauth.AccessTokenTTL),
	}, nil
}

// Logout revokes the current session.
func (s *AuthService) Logout(ctx context.Context, userID, sessionID string) error {
	sid, err := repository.ParseUUID(sessionID)
	if err != nil {
		return errs.New(errs.Unauthenticated)
	}
	now := s.d.Clock.Now()
	return s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		_, err := repository.Queries(tx).RevokeSessionByID(ctx, sqlcgen.RevokeSessionByIDParams{
			ID:        sid,
			UserID:    userID,
			RevokedAt: repository.Timestamptz(now),
		})
		if isNotFound(err) {
			return nil
		}
		return err
	})
}

// EnrollTOTP returns the pending TOTP secret (or creates one) until verified.
func (s *AuthService) EnrollTOTP(ctx context.Context, userID string) (TOTPEnrollResult, error) {
	now := s.d.Clock.Now()
	var res TOTPEnrollResult
	err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		q := repository.Queries(tx)
		u, err := q.GetUserByID(ctx, userID)
		if err != nil {
			return err
		}
		if u.TotpEnrolledAt.Valid {
			return errs.New(errs.TOTPAlreadyEnrolled)
		}
		label := u.DisplayName
		if u.Email.Valid && u.Email.String != "" {
			label = u.Email.String
		} else if u.PhoneE164.Valid && u.PhoneE164.String != "" {
			label = u.PhoneE164.String
		}
		if len(u.TotpSecretEnc) > 0 {
			pt, err := auth.DecryptSecret(s.d.TOTPEncKey, u.TotpSecretEnc)
			if err != nil {
				return err
			}
			secret := string(pt)
			uri, err := auth.TOTPAuthURI(secret, label)
			if err != nil {
				return err
			}
			res = TOTPEnrollResult{OTPAuthURI: uri, SecretBase32: secret}
			return nil
		}
		key, err := auth.GenerateTOTPKey(label)
		if err != nil {
			return err
		}
		enc, err := auth.EncryptSecret(s.d.TOTPEncKey, []byte(key.SecretBase32))
		if err != nil {
			return err
		}
		if err := q.SetUserTOTPSecret(ctx, sqlcgen.SetUserTOTPSecretParams{
			ID:            userID,
			TotpSecretEnc: enc,
			UpdatedAt:     repository.Timestamptz(now),
		}); err != nil {
			return err
		}
		res = TOTPEnrollResult{OTPAuthURI: key.OTPAuthURI, SecretBase32: key.SecretBase32}
		return nil
	})
	return res, err
}

// VerifyTOTP validates a 6-digit RFC 6238 code (±1 step drift, no reuse within
// window), issues 10 recovery codes on first verification, updates session MFA,
// and returns a fresh access JWT carrying the mfa claim.
func (s *AuthService) VerifyTOTP(ctx context.Context, userID, sessionID, code string) (TOTPVerifyResult, error) {
	sid, err := repository.ParseUUID(sessionID)
	if err != nil {
		return TOTPVerifyResult{}, errs.New(errs.Unauthenticated)
	}
	if len(code) != 6 {
		return TOTPVerifyResult{}, errs.New(errs.ValidationFailed).WithDetails(map[string]any{
			"fields": map[string]string{"code": "must be 6 digits"},
		})
	}
	now := s.d.Clock.Now()
	var out TOTPVerifyResult
	var role string

	if err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		q := repository.Queries(tx)
		u, err := q.GetUserByID(ctx, userID)
		if err != nil {
			return err
		}
		if len(u.TotpSecretEnc) == 0 {
			return errs.New(errs.TOTPInvalid)
		}
		pt, err := auth.DecryptSecret(s.d.TOTPEncKey, u.TotpSecretEnc)
		if err != nil {
			return err
		}
		step, ok := auth.ValidateTOTPCode(code, string(pt), now)
		if !ok {
			return errs.New(errs.TOTPInvalid)
		}
		firstEnroll := !u.TotpEnrolledAt.Valid
		_, err = q.VerifyAndEnrollUserTOTP(ctx, sqlcgen.VerifyAndEnrollUserTOTPParams{
			ID:               userID,
			UpdatedAt:        repository.Timestamptz(now),
			TotpLastUsedStep: pgtype.Int8{Int64: step, Valid: true},
		})
		if err != nil {
			if isNotFound(err) {
				return errs.New(errs.TOTPInvalid)
			}
			return err
		}
		if err := q.SetSessionMFAVerified(ctx, sqlcgen.SetSessionMFAVerifiedParams{
			ID:            sid,
			MfaVerifiedAt: repository.Timestamptz(now),
			UserID:        userID,
		}); err != nil {
			return err
		}
		if firstEnroll {
			codes, err := s.replaceRecoveryCodesTx(ctx, q, userID, now)
			if err != nil {
				return err
			}
			out.RecoveryCodes = codes
		}
		role = u.PlatformRole
		out.MFAVerifiedAt = now
		return nil
	}); err != nil {
		return TOTPVerifyResult{}, err
	}

	token, err := s.d.JWT.SignAccess(userID, sessionID, role, &now, now)
	if err != nil {
		return TOTPVerifyResult{}, err
	}
	out.AccessToken = token
	return out, nil
}

// RecoverTOTP consumes one single-use recovery code, marks MFA verified on the
// session, and returns a fresh access JWT.
func (s *AuthService) RecoverTOTP(ctx context.Context, userID, sessionID, rawCode string) (TOTPRecoverResult, error) {
	sid, err := repository.ParseUUID(sessionID)
	if err != nil {
		return TOTPRecoverResult{}, errs.New(errs.Unauthenticated)
	}
	normalized := domainauth.NormalizeRecoveryCode(rawCode)
	if len(normalized) != domainauth.RecoveryCodeLength {
		return TOTPRecoverResult{}, errs.New(errs.TOTPInvalid)
	}
	now := s.d.Clock.Now()
	var out TOTPRecoverResult
	var role string

	if err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		q := repository.Queries(tx)
		u, err := q.GetUserByID(ctx, userID)
		if err != nil {
			return err
		}
		if !u.TotpEnrolledAt.Valid {
			return errs.New(errs.TOTPInvalid)
		}
		rows, err := q.ListUnusedRecoveryCodes(ctx, userID)
		if err != nil {
			return err
		}
		var matchedID pgtype.UUID
		for _, r := range rows {
			if auth.MatchSaltedCode(r.Salt, r.CodeHash, normalized) {
				matchedID = r.ID
				break
			}
		}
		if !matchedID.Valid {
			return errs.New(errs.TOTPInvalid)
		}
		if _, err := q.MarkRecoveryCodeUsed(ctx, sqlcgen.MarkRecoveryCodeUsedParams{
			ID:     matchedID,
			UsedAt: repository.Timestamptz(now),
			UserID: userID,
		}); err != nil {
			if isNotFound(err) {
				return errs.New(errs.TOTPInvalid)
			}
			return err
		}
		if err := q.SetSessionMFAVerified(ctx, sqlcgen.SetSessionMFAVerifiedParams{
			ID:            sid,
			MfaVerifiedAt: repository.Timestamptz(now),
			UserID:        userID,
		}); err != nil {
			return err
		}
		rem, err := q.CountUnusedRecoveryCodes(ctx, userID)
		if err != nil {
			return err
		}
		role = u.PlatformRole
		out.MFAVerifiedAt = now
		out.RemainingCodes = int(rem)
		return nil
	}); err != nil {
		return TOTPRecoverResult{}, err
	}

	token, err := s.d.JWT.SignAccess(userID, sessionID, role, &now, now)
	if err != nil {
		return TOTPRecoverResult{}, err
	}
	out.AccessToken = token
	return out, nil
}

// RegenerateRecoveryCodes replaces unused recovery codes after verifying recent MFA.
func (s *AuthService) RegenerateRecoveryCodes(ctx context.Context, userID string, mfaVerifiedAt *time.Time) ([]string, error) {
	now := s.d.Clock.Now()
	var codes []string
	err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		q := repository.Queries(tx)
		u, err := q.GetUserByID(ctx, userID)
		if err != nil {
			return err
		}
		if !domainauth.IsMFAFresh(mfaVerifiedAt, now) {
			return errs.New(errs.MFARequired).WithDetails(map[string]any{
				"enrolled": u.TotpEnrolledAt.Valid,
			})
		}
		codes, err = s.replaceRecoveryCodesTx(ctx, q, userID, now)
		return err
	})
	return codes, err
}

func (s *AuthService) replaceRecoveryCodesTx(ctx context.Context, q *sqlcgen.Queries, userID string, now time.Time) ([]string, error) {
	if err := q.DeleteUnusedRecoveryCodes(ctx, userID); err != nil {
		return nil, err
	}
	plain, hashes, salts, err := auth.GenerateRecoveryCodes(domainauth.RecoveryCodeCount)
	if err != nil {
		return nil, err
	}
	for i := range plain {
		if err := q.InsertRecoveryCode(ctx, sqlcgen.InsertRecoveryCodeParams{
			ID:        repository.MustUUIDBytes(id.NewUUIDBytes()),
			UserID:    userID,
			CodeHash:  hashes[i],
			Salt:      salts[i],
			CreatedAt: repository.Timestamptz(now),
		}); err != nil {
			return nil, err
		}
	}
	return plain, nil
}

// IsTOTPEnrolled reports whether userID has completed TOTP enrollment.
func (s *AuthService) IsTOTPEnrolled(ctx context.Context, userID string) (bool, error) {
	var enrolled bool
	err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		u, err := repository.Queries(tx).GetUserByID(ctx, userID)
		if err != nil {
			return err
		}
		enrolled = u.TotpEnrolledAt.Valid
		return nil
	})
	return enrolled, err
}

// GetMe returns the signed-in user's profile and linked identities.
func (s *AuthService) GetMe(ctx context.Context, userID string) (UserView, error) {
	var out UserView
	err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		q := repository.Queries(tx)
		u, err := q.GetUserByID(ctx, userID)
		if err != nil {
			return err
		}
		ids, err := q.ListIdentitiesByUser(ctx, userID)
		if err != nil {
			return err
		}
		out = buildUserView(u, ids)
		return nil
	})
	return out, err
}

// UpdateMe updates display_name, phone_e164 (unverified when changed), and marketing_opt_in.
func (s *AuthService) UpdateMe(ctx context.Context, userID string, in UpdateMeInput) (UserView, error) {
	now := s.d.Clock.Now()
	var out UserView
	err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		q := repository.Queries(tx)
		u, err := q.GetUserByID(ctx, userID)
		if err != nil {
			return err
		}
		fields := map[string]string{}

		displayName := u.DisplayName
		if in.DisplayName != nil {
			norm, ok := domainauth.ValidateDisplayName(*in.DisplayName)
			if !ok {
				fields["display_name"] = "must be 1 to 80 characters"
			} else {
				displayName = norm
			}
		}

		phone := u.PhoneE164
		phoneVerified := u.PhoneVerified
		if in.PhoneSet {
			if in.PhoneE164 == nil || *in.PhoneE164 == "" {
				phone = pgtype.Text{}
				phoneVerified = false
			} else {
				norm, ok := domainauth.NormalizePhoneE164(*in.PhoneE164)
				if !ok {
					fields["phone_e164"] = "must be a valid phone number with its area code"
				} else if !phone.Valid || phone.String != norm {
					phone = pgtype.Text{String: norm, Valid: true}
					phoneVerified = false
				}
			}
		}

		if len(fields) > 0 {
			return errs.New(errs.ValidationFailed).WithDetails(map[string]any{"fields": fields})
		}

		marketingOptIn := u.MarketingOptIn
		marketingAt := u.MarketingOptInAt
		if in.MarketingOptIn != nil && *in.MarketingOptIn != marketingOptIn {
			marketingOptIn = *in.MarketingOptIn
			if marketingOptIn {
				marketingAt = repository.Timestamptz(now)
			} else {
				marketingAt = pgtype.Timestamptz{}
			}
		}

		updated, err := q.UpdateUserProfile(ctx, sqlcgen.UpdateUserProfileParams{
			ID:               userID,
			DisplayName:      displayName,
			PhoneE164:        phone,
			PhoneVerified:    phoneVerified,
			MarketingOptIn:   marketingOptIn,
			MarketingOptInAt: marketingAt,
			UpdatedAt:        repository.Timestamptz(now),
		})
		if err != nil {
			return err
		}
		if err := q.SyncSelfAttendee(ctx, sqlcgen.SyncSelfAttendeeParams{
			UserID: userID, Now: repository.Timestamptz(now),
		}); err != nil {
			return err
		}
		ids, err := q.ListIdentitiesByUser(ctx, userID)
		if err != nil {
			return err
		}
		out = buildUserView(updated, ids)
		return nil
	})
	return out, err
}

type sessionCursor struct {
	CreatedAt int64  `json:"c"`
	ID        string `json:"i"`
}

// ListSessions returns active sessions for userID with keyset pagination.
func (s *AuthService) ListSessions(ctx context.Context, userID, currentSessionID, rawCursor string, limit int) (SessionsPage, error) {
	now := s.d.Clock.Now()
	var pos *sessionCursor
	if rawCursor != "" {
		var c sessionCursor
		if err := s.d.Cursors.Decode(rawCursor, &c); err != nil {
			return SessionsPage{}, errs.New(errs.ValidationFailed).WithDetails(map[string]any{
				"fields": map[string]string{"cursor": "invalid or expired"},
			})
		}
		pos = &c
	}

	var out SessionsPage
	err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		q := repository.Queries(tx)
		fetchLimit := int32(limit + 1) // #nosec G115 -- limit is bounded <= 50
		var items []SessionView
		if pos == nil {
			rows, err := q.ListSessionsFirst(ctx, sqlcgen.ListSessionsFirstParams{
				UserID:    userID,
				ExpiresAt: repository.Timestamptz(now),
				Limit:     fetchLimit,
			})
			if err != nil {
				return err
			}
			items = mapFirstSessions(rows, currentSessionID)
		} else {
			uid, err := repository.ParseUUID(pos.ID)
			if err != nil {
				return errs.New(errs.ValidationFailed).WithDetails(map[string]any{
					"fields": map[string]string{"cursor": "invalid"},
				})
			}
			rows, err := q.ListSessionsAfter(ctx, sqlcgen.ListSessionsAfterParams{
				UserID:          userID,
				ExpiresAt:       repository.Timestamptz(now),
				CursorCreatedAt: repository.Timestamptz(time.Unix(0, pos.CreatedAt)),
				CursorID:        uid,
				Limit:           fetchLimit,
			})
			if err != nil {
				return err
			}
			items = mapAfterSessions(rows, currentSessionID)
		}
		if len(items) > limit {
			last := items[limit-1]
			items = items[:limit]
			tok, err := s.d.Cursors.Encode(sessionCursor{
				CreatedAt: last.CreatedAt.UnixNano(),
				ID:        last.ID,
			})
			if err != nil {
				return err
			}
			out.NextCursor = &tok
		}
		if items == nil {
			items = []SessionView{}
		}
		out.Items = items
		return nil
	})
	return out, err
}

// RevokeSession revokes one session owned by userID; returns NOT_FOUND otherwise.
func (s *AuthService) RevokeSession(ctx context.Context, userID, sessionID string) error {
	sid, err := repository.ParseUUID(sessionID)
	if err != nil {
		return errs.New(errs.NotFound)
	}
	now := s.d.Clock.Now()
	return s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		_, err := repository.Queries(tx).RevokeSessionByID(ctx, sqlcgen.RevokeSessionByIDParams{
			ID:        sid,
			UserID:    userID,
			RevokedAt: repository.Timestamptz(now),
		})
		if isNotFound(err) {
			return errs.New(errs.NotFound)
		}
		return err
	})
}

// UnlinkIdentity deletes identityID if owned by userID and another identity remains.
func (s *AuthService) UnlinkIdentity(ctx context.Context, userID, identityID string) error {
	return s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		q := repository.Queries(tx)
		ids, err := q.ListIdentitiesByUser(ctx, userID)
		if err != nil {
			return err
		}
		var owned bool
		for _, r := range ids {
			if r.ID == identityID {
				owned = true
				break
			}
		}
		if !owned {
			return errs.New(errs.NotFound)
		}
		if len(ids) <= 1 {
			return errs.New(errs.LastIdentity)
		}
		if _, err := q.DeleteIdentityByID(ctx, sqlcgen.DeleteIdentityByIDParams{
			ID:     identityID,
			UserID: userID,
		}); err != nil {
			if isNotFound(err) {
				return errs.New(errs.NotFound)
			}
			return err
		}
		return nil
	})
}

// TouchLastActive updates users.last_active_at at most once every 15 minutes.
func (s *AuthService) TouchLastActive(ctx context.Context, userID string) {
	now := s.d.Clock.Now()
	threshold := now.Add(-domainauth.LastActiveThrottle)
	_ = s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: userID}, func(ctx context.Context, tx pgx.Tx) error {
		return repository.Queries(tx).TouchUserLastActive(ctx, sqlcgen.TouchUserLastActiveParams{
			ID:             userID,
			LastActiveAt:   repository.Timestamptz(now),
			LastActiveAt_2: repository.Timestamptz(threshold),
		})
	})
}

func isNotFound(err error) bool {
	return errors.Is(err, repository.ErrNotFound) || errors.Is(err, pgx.ErrNoRows)
}

func buildUserView(u sqlcgen.User, ids []sqlcgen.Identity) UserView {
	var phone *string
	if u.PhoneE164.Valid {
		v := u.PhoneE164.String
		phone = &v
	}
	var email *string
	if u.Email.Valid {
		v := u.Email.String
		email = &v
	}
	linked := make([]LinkedIdentityView, len(ids))
	for i, r := range ids {
		linked[i] = LinkedIdentityView{
			ID:       r.ID,
			IDP:      r.Provider,
			LinkedAt: r.CreatedAt.Time.UTC(),
		}
	}
	return UserView{
		ID:             u.ID,
		DisplayName:    u.DisplayName,
		PhoneE164:      phone,
		PhoneVerified:  u.PhoneVerified,
		Email:          email,
		EmailVerified:  u.EmailVerified,
		PlatformRole:   u.PlatformRole,
		AccountStatus:  u.AccountStatus,
		TOTPEnrolled:   u.TotpEnrolledAt.Valid,
		MarketingOptIn: u.MarketingOptIn,
		Identities:     linked,
		CreatedAt:      u.CreatedAt.Time.UTC(),
	}
}

func mapFirstSessions(rows []sqlcgen.ListSessionsFirstRow, currentSID string) []SessionView {
	out := make([]SessionView, len(rows))
	for i, r := range rows {
		idStr := r.ID.String()
		out[i] = SessionView{
			ID:          idStr,
			DeviceLabel: r.DeviceLabel,
			IPPrefix:    formatPrefix(r.IpPrefix),
			CreatedAt:   r.CreatedAt.Time.UTC(),
			LastUsedAt:  r.LastUsedAt.Time.UTC(),
			Current:     idStr == currentSID,
		}
	}
	return out
}

func mapAfterSessions(rows []sqlcgen.ListSessionsAfterRow, currentSID string) []SessionView {
	out := make([]SessionView, len(rows))
	for i, r := range rows {
		idStr := r.ID.String()
		out[i] = SessionView{
			ID:          idStr,
			DeviceLabel: r.DeviceLabel,
			IPPrefix:    formatPrefix(r.IpPrefix),
			CreatedAt:   r.CreatedAt.Time.UTC(),
			LastUsedAt:  r.LastUsedAt.Time.UTC(),
			Current:     idStr == currentSID,
		}
	}
	return out
}

func formatPrefix(p netip.Prefix) string {
	if !p.IsValid() {
		return ""
	}
	return p.Masked().String()
}
