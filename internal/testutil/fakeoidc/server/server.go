// Package server implements an in-memory OpenID Connect provider for local
// development and automated integration/E2E tests.
package server

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Persona describes a test identity returned by the fake OIDC provider.
type Persona struct {
	Subject       string
	Name          string
	PhoneE164     string
	PhoneVerified bool
	Email         string
	EmailVerified bool
}

// Default personas for Telegram and Google sign-in.
var (
	DefaultTelegramPersona = Persona{
		Subject:       "tg_100001",
		Name:          "Abebe Kebede",
		PhoneE164:     "+251911234567",
		PhoneVerified: true,
	}
	DefaultGooglePersona = Persona{
		Subject:       "gg_200001",
		Name:          "Sara Tadesse",
		Email:         "sara@example.com",
		EmailVerified: true,
	}
)

type authCode struct {
	clientID      string
	redirectURI   string
	nonce         string
	codeChallenge string
	persona       Persona
	expiresAt     time.Time
}

// Config customizes the fake OIDC provider behavior.
type Config struct {
	// Issuer is returned in discovery metadata and ID tokens. When empty, the
	// incoming request's scheme and host are used.
	Issuer string
	// AutoApprove immediately redirects with an authorization code instead of
	// rendering the HTML approval/cancel screen.
	AutoApprove bool
	// TamperNonce replaces the nonce in the signed ID token when true (for tests).
	TamperNonce bool
	// TelegramPersona overrides the default Telegram persona.
	TelegramPersona *Persona
	// GooglePersona overrides the default Google persona.
	GooglePersona *Persona
}

// Provider is an HTTP handler implementing OIDC discovery, JWKS, authorize, and token.
type Provider struct {
	mu    sync.Mutex
	cfg   Config
	key   *rsa.PrivateKey
	kid   string
	codes map[string]authCode
}

// New creates a fake OIDC Provider with a fresh RSA-2048 signing key.
func New(cfg Config) (*Provider, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	return &Provider{
		cfg:   cfg,
		key:   key,
		kid:   "fakeoidc-1",
		codes: make(map[string]authCode),
	}, nil
}

// SetTelegramPersona updates the persona used for phone-scoped requests.
func (p *Provider) SetTelegramPersona(persona Persona) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg.TelegramPersona = &persona
}

// SetGooglePersona updates the persona used for email-scoped requests.
func (p *Provider) SetGooglePersona(persona Persona) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg.GooglePersona = &persona
}

// SetTamperNonce toggles nonce tampering for negative tests.
func (p *Provider) SetTamperNonce(v bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg.TamperNonce = v
}

// Handler returns the HTTP mux for the fake OIDC provider.
func (p *Provider) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("GET /.well-known/openid-configuration", p.handleDiscovery)
	mux.HandleFunc("GET /jwks.json", p.handleJWKS)
	mux.HandleFunc("GET /authorize", p.handleAuthorize)
	mux.HandleFunc("POST /authorize", p.handleAuthorizeApprove)
	mux.HandleFunc("POST /token", p.handleToken)
	mux.HandleFunc("GET /code", handleDemoCode)
	mux.Handle("GET /style.css", http.FileServerFS(assets))
	mux.Handle("GET /onest-latin.woff2", http.FileServerFS(assets))
	return mux
}

func (p *Provider) issuerFor(r *http.Request) string {
	p.mu.Lock()
	iss := p.cfg.Issuer
	p.mu.Unlock()
	if iss != "" {
		return strings.TrimRight(iss, "/")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// mayReturnTo keeps a public demo from sending people to other sites: with an
// issuer set, only its own host and this machine are allowed.
func (p *Provider) mayReturnTo(redirectURI string) bool {
	p.mu.Lock()
	issuer, err := url.Parse(p.cfg.Issuer)
	p.mu.Unlock()
	if err != nil || issuer.Host == "" {
		return err == nil
	}
	to, err := url.Parse(redirectURI)
	if err != nil || (to.Scheme != "http" && to.Scheme != "https") {
		return false
	}
	switch to.Hostname() {
	case issuer.Hostname(), "localhost", "127.0.0.1":
		return true
	}
	return false
}

func (p *Provider) handleDiscovery(w http.ResponseWriter, r *http.Request) {
	iss := p.issuerFor(r)
	doc := map[string]any{
		"issuer":                                iss,
		"authorization_endpoint":                iss + "/authorize",
		"token_endpoint":                        iss + "/token",
		"jwks_uri":                              iss + "/jwks.json",
		"response_types_supported":              []string{"code"},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"code_challenge_methods_supported":      []string{"S256"},
	}
	writeJSON(w, http.StatusOK, doc)
}

func (p *Provider) handleJWKS(w http.ResponseWriter, _ *http.Request) {
	pub := p.key.PublicKey
	n := base64.RawURLEncoding.EncodeToString(pub.N.Bytes())
	e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes())
	writeJSON(w, http.StatusOK, map[string]any{
		"keys": []map[string]any{{
			"kty": "RSA",
			"alg": "RS256",
			"use": "sig",
			"kid": p.kid,
			"n":   n,
			"e":   e,
		}},
	})
}

func (p *Provider) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	clientID := q.Get("client_id")
	redirectURI := q.Get("redirect_uri")
	state := q.Get("state")
	nonce := q.Get("nonce")
	challenge := q.Get("code_challenge")
	scope := q.Get("scope")

	if redirectURI == "" || clientID == "" || state == "" {
		http.Error(w, "missing required authorize parameters", http.StatusBadRequest)
		return
	}
	if !p.mayReturnTo(redirectURI) {
		http.Error(w, "redirect_uri is not on this host", http.StatusBadRequest)
		return
	}

	persona := p.personaForScope(scope)
	if sub := q.Get("sub"); sub != "" {
		persona.Subject = sub
	}
	if name := q.Get("name"); name != "" {
		persona.Name = name
	}

	p.mu.Lock()
	autoApprove := p.cfg.AutoApprove
	p.mu.Unlock()

	if autoApprove || q.Get("auto") == "1" {
		code := p.issueCode(authCode{
			clientID:      clientID,
			redirectURI:   redirectURI,
			nonce:         nonce,
			codeChallenge: challenge,
			persona:       persona,
			expiresAt:     time.Now().Add(5 * time.Minute),
		})
		redirectWithQuery(w, r, redirectURI, url.Values{"code": {code}, "state": {state}})
		return
	}

	if q.Get("action") == "cancel" {
		redirectWithQuery(w, r, redirectURI, url.Values{"error": {"access_denied"}, "state": {state}})
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	cancelHref := buildRedirect(redirectURI, url.Values{"error": {"access_denied"}, "state": {state}})
	if err := signInPage.Execute(w, map[string]any{
		"Provider": providerLabel(scope), "Persona": persona, "Demo": demoFor(scope), "Cancel": cancelHref,
		"Fields": map[string]string{
			"client_id": clientID, "redirect_uri": redirectURI, "state": state, "nonce": nonce, "code_challenge": challenge, "scope": scope,
		},
	}); err != nil {
		http.Error(w, "render: "+err.Error(), http.StatusInternalServerError)
	}
}

func (p *Provider) handleAuthorizeApprove(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	redirectURI := r.FormValue("redirect_uri")
	state := r.FormValue("state")
	if redirectURI == "" || state == "" {
		http.Error(w, "missing redirect_uri or state", http.StatusBadRequest)
		return
	}
	// The form lets a tester sign in as another account (several users in one E2E run).
	if !p.mayReturnTo(redirectURI) {
		http.Error(w, "redirect_uri is not on this host", http.StatusBadRequest)
		return
	}
	persona := p.personaForScope(r.FormValue("scope"))
	if demo, ok := demoPersona(r.FormValue("account")); ok {
		persona = demo
	} else if sub := strings.TrimSpace(r.FormValue("sub")); sub != "" {
		persona.Subject = sub
	}
	if name := strings.TrimSpace(r.FormValue("name")); name != "" && r.FormValue("account") == "" {
		persona.Name = name
	}
	code := p.issueCode(authCode{
		clientID:      r.FormValue("client_id"),
		redirectURI:   redirectURI,
		nonce:         r.FormValue("nonce"),
		codeChallenge: r.FormValue("code_challenge"),
		persona:       persona,
		expiresAt:     time.Now().Add(5 * time.Minute),
	})
	redirectWithQuery(w, r, redirectURI, url.Values{"code": {code}, "state": {state}})
}

func (p *Provider) handleToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	code := r.FormValue("code")
	verifier := r.FormValue("code_verifier")

	p.mu.Lock()
	entry, ok := p.codes[code]
	if ok {
		delete(p.codes, code)
	}
	tamperNonce := p.cfg.TamperNonce
	p.mu.Unlock()

	if !ok || time.Now().After(entry.expiresAt) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		return
	}
	if entry.codeChallenge != "" {
		sum := sha256.Sum256([]byte(verifier))
		gotChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
		if gotChallenge != entry.codeChallenge {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
			return
		}
	}

	nonce := entry.nonce
	if tamperNonce {
		nonce = "tampered-nonce"
	}

	now := time.Now().UTC()
	claims := map[string]any{
		"iss":   p.issuerFor(r),
		"aud":   entry.clientID,
		"sub":   entry.persona.Subject,
		"name":  entry.persona.Name,
		"nonce": nonce,
		"iat":   now.Unix(),
		"exp":   now.Add(5 * time.Minute).Unix(),
	}
	if entry.persona.PhoneE164 != "" {
		claims["phone_number"] = entry.persona.PhoneE164
		claims["phone_number_verified"] = entry.persona.PhoneVerified
	}
	if entry.persona.Email != "" {
		claims["email"] = entry.persona.Email
		claims["email_verified"] = entry.persona.EmailVerified
	}

	idToken, err := p.signRS256(claims)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": "fake-access-token",
		"token_type":   "Bearer",
		"expires_in":   300,
		"id_token":     idToken,
	})
}

func (p *Provider) personaForScope(scope string) Persona {
	p.mu.Lock()
	defer p.mu.Unlock()
	if strings.Contains(scope, "phone") {
		if p.cfg.TelegramPersona != nil {
			return *p.cfg.TelegramPersona
		}
		return DefaultTelegramPersona
	}
	if p.cfg.GooglePersona != nil {
		return *p.cfg.GooglePersona
	}
	return DefaultGooglePersona
}

func providerLabel(scope string) string {
	if strings.Contains(scope, "phone") {
		return "Telegram"
	}
	return "Google"
}

func (p *Provider) issueCode(ac authCode) string {
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	code := hex.EncodeToString(raw[:])
	p.mu.Lock()
	p.codes[code] = ac
	p.mu.Unlock()
	return code
}

func (p *Provider) signRS256(claims map[string]any) (string, error) {
	hdrBytes, err := json.Marshal(map[string]string{
		"alg": "RS256",
		"typ": "JWT",
		"kid": p.kid,
	})
	if err != nil {
		return "", err
	}
	clmBytes, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	signingInput := base64.RawURLEncoding.EncodeToString(hdrBytes) + "." + base64.RawURLEncoding.EncodeToString(clmBytes)
	sum := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, p.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func buildRedirect(base string, params url.Values) string {
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	q := u.Query()
	for k, vs := range params {
		for _, v := range vs {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func redirectWithQuery(w http.ResponseWriter, r *http.Request, base string, params url.Values) {
	// #nosec G710 -- fake OIDC dev/test helper intentionally redirects back to the client redirect_uri.
	http.Redirect(w, r, buildRedirect(base, params), http.StatusFound)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
