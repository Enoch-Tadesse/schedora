// Package oidc wraps OpenID Connect authorization code flow with PKCE and nonce
// verification for Telegram and Google sign-in (TSP §4.2, §5.1).
package oidc

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	coreoidc "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	domainauth "github.com/schedora/schedora/internal/domain/auth"
	"github.com/schedora/schedora/internal/platform"
)

const outboundTimeout = 5 * time.Second

// Claims are the verified identity claims extracted from an ID token.
type Claims struct {
	Subject       string
	DisplayName   string
	PhoneE164     string
	PhoneVerified bool
	Email         string
	EmailVerified bool
}

// StartResult contains the generated OIDC parameters for an auth flow.
type StartResult struct {
	AuthURL      string
	State        string
	Nonce        string
	CodeVerifier string
}

// Client exchanges OIDC codes and verifies ID tokens for Telegram and Google.
type Client struct {
	httpClient *http.Client
	providers  map[domainauth.Provider]*providerEntry
}

type providerEntry struct {
	cfg    platform.OIDCClient
	scopes []string

	mu       sync.Mutex
	provider *coreoidc.Provider
	verifier *coreoidc.IDTokenVerifier
}

// NewClient creates an OIDC client for telegram and google using the configured issuers.
func NewClient(telegram, google platform.OIDCClient) *Client {
	return &Client{
		httpClient: &http.Client{Timeout: outboundTimeout},
		providers: map[domainauth.Provider]*providerEntry{
			domainauth.ProviderTelegram: {
				cfg:    telegram,
				scopes: []string{coreoidc.ScopeOpenID, "profile", "phone"},
			},
			domainauth.ProviderGoogle: {
				cfg:    google,
				scopes: []string{coreoidc.ScopeOpenID, "email", "profile"},
			},
		},
	}
}

func (c *Client) ensureProvider(ctx context.Context, p domainauth.Provider) (*providerEntry, error) {
	entry, ok := c.providers[p]
	if !ok {
		return nil, fmt.Errorf("oidc: unsupported provider %q", p)
	}
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.provider != nil {
		return entry, nil
	}
	oidcCtx := coreoidc.ClientContext(ctx, c.httpClient)
	prov, err := coreoidc.NewProvider(oidcCtx, entry.cfg.IssuerURL)
	if err != nil {
		return nil, fmt.Errorf("oidc discover %s: %w", p, err)
	}
	entry.provider = prov
	entry.verifier = prov.Verifier(&coreoidc.Config{ClientID: entry.cfg.ClientID})
	return entry, nil
}

// Start builds an OIDC authorization URL with PKCE (S256), state, and nonce.
func (c *Client) Start(ctx context.Context, p domainauth.Provider, redirectURL string) (StartResult, error) {
	entry, err := c.ensureProvider(ctx, p)
	if err != nil {
		return StartResult{}, err
	}
	state, err := randomURLSafe(32)
	if err != nil {
		return StartResult{}, err
	}
	nonce, err := randomURLSafe(32)
	if err != nil {
		return StartResult{}, err
	}
	verifier := oauth2.GenerateVerifier()

	oauthCfg := oauth2.Config{
		ClientID:     entry.cfg.ClientID,
		ClientSecret: entry.cfg.ClientSecret,
		Endpoint:     entry.provider.Endpoint(),
		RedirectURL:  redirectURL,
		Scopes:       entry.scopes,
	}
	authURL := oauthCfg.AuthCodeURL(
		state,
		oauth2.S256ChallengeOption(verifier),
		coreoidc.Nonce(nonce),
	)
	return StartResult{
		AuthURL:      authURL,
		State:        state,
		Nonce:        nonce,
		CodeVerifier: verifier,
	}, nil
}

// ErrNonceMismatch is returned when the ID token nonce does not match the stored state.
var ErrNonceMismatch = errors.New("oidc: nonce mismatch")

// Exchange trades code (with PKCE code_verifier) for an ID token and validates
// signature, audience, expiry, and expectedNonce.
func (c *Client) Exchange(ctx context.Context, p domainauth.Provider, redirectURL, code, codeVerifier, expectedNonce string) (Claims, error) {
	entry, err := c.ensureProvider(ctx, p)
	if err != nil {
		return Claims{}, err
	}
	oauthCfg := oauth2.Config{
		ClientID:     entry.cfg.ClientID,
		ClientSecret: entry.cfg.ClientSecret,
		Endpoint:     entry.provider.Endpoint(),
		RedirectURL:  redirectURL,
		Scopes:       entry.scopes,
	}
	oidcCtx, cancel := context.WithTimeout(coreoidc.ClientContext(ctx, c.httpClient), outboundTimeout)
	defer cancel()

	tok, err := oauthCfg.Exchange(oidcCtx, code, oauth2.VerifierOption(codeVerifier))
	if err != nil {
		return Claims{}, fmt.Errorf("oidc exchange: %w", err)
	}
	rawIDToken, ok := tok.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return Claims{}, errors.New("oidc: missing id_token in token response")
	}
	idToken, err := entry.verifier.Verify(oidcCtx, rawIDToken)
	if err != nil {
		return Claims{}, fmt.Errorf("oidc verify id_token: %w", err)
	}
	if idToken.Nonce != expectedNonce {
		return Claims{}, ErrNonceMismatch
	}

	var raw struct {
		Sub                 string `json:"sub"`
		Name                string `json:"name"`
		PhoneNumber         string `json:"phone_number"`
		PhoneNumberVerified bool   `json:"phone_number_verified"`
		Email               string `json:"email"`
		EmailVerified       bool   `json:"email_verified"`
	}
	if err := idToken.Claims(&raw); err != nil {
		return Claims{}, fmt.Errorf("oidc decode claims: %w", err)
	}
	if raw.Sub == "" {
		return Claims{}, errors.New("oidc: empty subject claim")
	}
	out := Claims{
		Subject:     raw.Sub,
		DisplayName: raw.Name,
	}
	if p == domainauth.ProviderTelegram && raw.PhoneNumber != "" && raw.PhoneNumberVerified {
		if norm, ok := domainauth.NormalizePhoneE164(raw.PhoneNumber); ok {
			out.PhoneE164 = norm
			out.PhoneVerified = true
		}
	}
	if p == domainauth.ProviderGoogle && raw.Email != "" && raw.EmailVerified {
		out.Email = raw.Email
		out.EmailVerified = true
	}
	return out, nil
}

func randomURLSafe(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", fmt.Errorf("random bytes: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
