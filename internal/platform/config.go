// Package platform provides infrastructure configuration and clients.
package platform

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"

	"github.com/schedora/schedora/internal/platform/push"
)

// Environments.
const (
	EnvDevelopment = "development"
	EnvTest        = "test"
	EnvStaging     = "staging"
	EnvProduction  = "production"
)

// Config holds process configuration loaded from environment variables.
type Config struct {
	AppEnv            string
	APIAddr           string
	APIMetricsAddr    string
	WorkerMetricsAddr string
	LogLevel          slog.Level

	DatabaseURL   string
	DBAppRole     string // role the API switches to with SET ROLE; empty keeps the login role
	DBWorkerRole  string // role the worker switches to with SET ROLE
	RedisAddr     string
	RedisPassword string
	CORSOrigins   []string
	// TrustProxy: only a reverse proxy can reach the API (X-Forwarded-For).
	TrustProxy           bool
	CookieSecure         bool
	CursorKey            []byte
	JWTSigningKey        ed25519.PrivateKey
	JWTPreviousPublicKey ed25519.PublicKey
	TOTPEncryptionKey    []byte
	TombstoneHMACKey     []byte
	APIBaseURL           string
	WebBaseURL           string
	Push                 push.Config
	NotificationKey      []byte // signs what travels inside pushes; the API and the worker share it

	// SigninRateLimitPerMinute is the per-IP sign-in limit (TSP §6.3: 10).
	// Only development and test may raise it, for end-to-end runs that sign
	// in many accounts from one address.
	SigninRateLimitPerMinute int

	Features FeatureFlags
	// DemoSignIn offers the accounts of "seed demo" on the sign-in page.
	DemoSignIn bool
	Storage    StorageConfig
	Google     OIDCClient
	Telegram   OIDCClient

	// Warnings lists development fallbacks applied while loading.
	Warnings []string
}

// FeatureFlags holds runtime toggles controlled by configuration.
type FeatureFlags struct {
	// VerifiedPhoneRequirement controls whether providers may enable
	// require_verified_phone (TSP decision 30 / OD-02, default off).
	VerifiedPhoneRequirement bool
}

// StorageConfig configures the S3-compatible object store.
type StorageConfig struct {
	Endpoint  string // internal URL, e.g. http://localhost:9000
	PublicURL string // URL browsers use for pre-signed links; defaults to Endpoint
	Region    string
	Bucket    string
	AccessKey string
	SecretKey string
}

// OIDCClient configures one OpenID Connect sign-in provider.
type OIDCClient struct {
	IssuerURL    string
	ClientID     string
	ClientSecret string
}

// MissingConfigError lists every required variable that is not set.
type MissingConfigError struct {
	Vars []string
}

func (e *MissingConfigError) Error() string {
	return "missing required configuration: " + strings.Join(e.Vars, ", ")
}

type loader struct {
	env      string
	missing  []string
	invalid  []string
	warnings []string
}

// LoadConfig reads configuration from environment variables. Outside
// development and test it fails on any missing required value; in development
// and test, secrets that are not set get a development value and are listed
// in Config.Warnings.
func LoadConfig() (Config, error) {
	l := &loader{env: getEnvOrDefault("APP_ENV", EnvDevelopment)}
	local := l.env == EnvDevelopment || l.env == EnvTest

	cfg := Config{
		AppEnv:                   l.env,
		APIAddr:                  getEnvOrDefault("API_ADDR", ":8080"),
		APIMetricsAddr:           getEnvOrDefault("API_METRICS_ADDR", "127.0.0.1:9100"),
		WorkerMetricsAddr:        getEnvOrDefault("WORKER_METRICS_ADDR", "127.0.0.1:9101"),
		LogLevel:                 parseLogLevel(getEnvOrDefault("LOG_LEVEL", "info")),
		DatabaseURL:              l.required("DATABASE_URL"),
		DBAppRole:                getEnvOrDefault("DB_APP_ROLE", "schedora_app"),
		DBWorkerRole:             getEnvOrDefault("DB_WORKER_ROLE", "schedora_worker"),
		RedisAddr:                l.required("REDIS_ADDR"),
		RedisPassword:            os.Getenv("REDIS_PASSWORD"),
		CORSOrigins:              splitList(l.withLocalDefault("CORS_ORIGINS", "http://localhost:5173,http://127.0.0.1:5173")),
		TrustProxy:               l.boolean("TRUST_PROXY", false),
		CookieSecure:             l.boolean("COOKIE_SECURE", !local),
		APIBaseURL:               strings.TrimRight(l.withLocalDefault("API_BASE_URL", "http://localhost:8080"), "/"),
		WebBaseURL:               strings.TrimRight(l.withLocalDefault("WEB_BASE_URL", "http://localhost:5173"), "/"),
		SigninRateLimitPerMinute: l.localInteger("SIGNIN_RATE_LIMIT_PER_MINUTE", 10),
		Features: FeatureFlags{
			VerifiedPhoneRequirement: l.boolean("FEATURE_VERIFIED_PHONE_REQUIREMENT", false),
		},
		DemoSignIn: l.boolean("DEMO_SIGN_IN", false),
		Storage: StorageConfig{
			Endpoint:  l.required("S3_ENDPOINT"),
			PublicURL: os.Getenv("S3_PUBLIC_URL"),
			Region:    getEnvOrDefault("S3_REGION", "us-east-1"),
			Bucket:    getEnvOrDefault("S3_BUCKET", "schedora"),
			AccessKey: l.required("S3_ACCESS_KEY"),
			SecretKey: l.required("S3_SECRET_KEY"),
		},
		Google: OIDCClient{
			IssuerURL:    l.withLocalDefault("GOOGLE_OIDC_ISSUER", "http://localhost:8090"),
			ClientID:     l.withLocalDefault("GOOGLE_OIDC_CLIENT_ID", "schedora-dev-google"),
			ClientSecret: l.withLocalDefault("GOOGLE_OIDC_CLIENT_SECRET", "dev-secret"),
		},
		Telegram: OIDCClient{
			IssuerURL:    l.withLocalDefault("TELEGRAM_OIDC_ISSUER", "http://localhost:8090"),
			ClientID:     l.withLocalDefault("TELEGRAM_OIDC_CLIENT_ID", "schedora-dev-telegram"),
			ClientSecret: l.withLocalDefault("TELEGRAM_OIDC_CLIENT_SECRET", "dev-secret"),
		},
	}
	if cfg.Storage.PublicURL == "" {
		cfg.Storage.PublicURL = cfg.Storage.Endpoint
	}

	if cfg.DemoSignIn && !local {
		l.invalid = append(l.invalid, "DEMO_SIGN_IN lets anyone in, so it needs APP_ENV development or test")
	}

	cfg.CursorKey = l.key("CURSOR_SIGNING_KEY", 32)
	if seed := l.key("JWT_SIGNING_KEY", ed25519.SeedSize); len(seed) >= ed25519.SeedSize {
		cfg.JWTSigningKey = ed25519.NewKeyFromSeed(seed[:ed25519.SeedSize])
	}
	if prev := os.Getenv("JWT_PREVIOUS_PUBLIC_KEY"); prev != "" {
		b, err := decodeBase64(prev)
		if err != nil {
			l.invalid = append(l.invalid, "JWT_PREVIOUS_PUBLIC_KEY must be base64")
		} else if len(b) != ed25519.PublicKeySize {
			l.invalid = append(l.invalid, fmt.Sprintf("JWT_PREVIOUS_PUBLIC_KEY must decode to %d bytes", ed25519.PublicKeySize))
		} else {
			cfg.JWTPreviousPublicKey = ed25519.PublicKey(b)
		}
	}
	cfg.TOTPEncryptionKey = l.storedKey("TOTP_ENCRYPTION_KEY")
	cfg.TombstoneHMACKey = l.storedKey("TOMBSTONE_HMAC_KEY")
	l.push(&cfg)
	cfg.Warnings = l.warnings

	if len(l.invalid) > 0 {
		return cfg, fmt.Errorf("invalid configuration: %s", strings.Join(l.invalid, "; "))
	}
	if len(l.missing) > 0 {
		return cfg, &MissingConfigError{Vars: l.missing}
	}
	return cfg, nil
}

func (l *loader) local() bool { return l.env == EnvDevelopment || l.env == EnvTest }

func (l *loader) required(key string) string {
	v := os.Getenv(key)
	if v == "" {
		l.missing = append(l.missing, key)
	}
	return v
}

// withLocalDefault is required outside development and test.
func (l *loader) withLocalDefault(key, devDefault string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	if l.local() {
		return devDefault
	}
	l.missing = append(l.missing, key)
	return ""
}

// developmentPushSeed is public on purpose: it only lets the API and the
// worker of a development machine agree on push keys that nobody set.
const developmentPushSeed = "schedora development push keys, not a secret"

// push reads the Web Push settings. The API and the worker are separate
// processes that need the same keys, so development derives fixed ones instead
// of generating them.
func (l *loader) push(cfg *Config) {
	cfg.Push = push.Config{
		Keys: push.Keys{
			Public:  l.withLocalDefault("VAPID_PUBLIC_KEY", ""),
			Private: l.withLocalDefault("VAPID_PRIVATE_KEY", ""),
		},
		Subject: l.withLocalDefault("VAPID_SUBJECT", "mailto:dev@localhost"),
	}
	if l.local() {
		cfg.Push.FakeURL = getEnvOrDefault("FAKEPUSH_URL", "http://localhost:8091")
	}
	if l.local() && cfg.Push.Keys == (push.Keys{}) {
		keys, err := push.DeriveKeys([]byte(developmentPushSeed))
		if err != nil {
			l.invalid = append(l.invalid, "VAPID_PRIVATE_KEY: "+err.Error())
		}
		cfg.Push.Keys = keys
		l.warnings = append(l.warnings, "VAPID keys not set; using the development keys")
	} else if cfg.Push.Keys.Public != "" && cfg.Push.Keys.Private != "" {
		if err := cfg.Push.Keys.Check(); err != nil {
			l.invalid = append(l.invalid, err.Error())
		}
	}
	cfg.NotificationKey = l.storedKey("NOTIFICATION_KEY")
}

// storedKey reads a secret that protects stored data or is shared between
// processes. In development and test a missing one is fixed, not random, so
// that a restart can still read what it wrote.
func (l *loader) storedKey(name string) []byte {
	if l.local() && os.Getenv(name) == "" {
		sum := sha256.Sum256([]byte("schedora development " + name + ", not a secret"))
		l.warnings = append(l.warnings, name+" not set; using the development key")
		return sum[:]
	}
	return l.key(name, 32)
}

func (l *loader) boolean(key string, def bool) bool {
	raw := os.Getenv(key)
	if raw == "" {
		return def
	}
	b, err := strconv.ParseBool(raw)
	if err != nil {
		l.invalid = append(l.invalid, key+" must be true or false")
		return def
	}
	return b
}

// localInteger reads a positive integer that only development and test may
// change; other environments always get def.
func (l *loader) localInteger(key string, def int) int {
	raw := os.Getenv(key)
	if raw == "" || !l.local() {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		l.invalid = append(l.invalid, key+" must be a positive whole number")
		return def
	}
	return n
}

// key reads a base64 (standard or URL) secret of at least minLen bytes. In
// development and test a missing key is generated for this process only.
func (l *loader) key(name string, minLen int) []byte {
	raw := os.Getenv(name)
	if raw == "" {
		if !l.local() {
			l.missing = append(l.missing, name)
			return nil
		}
		b := make([]byte, minLen)
		if _, err := rand.Read(b); err != nil {
			l.invalid = append(l.invalid, name+": generate: "+err.Error())
			return nil
		}
		l.warnings = append(l.warnings, name+" not set; using a random key for this process")
		return b
	}
	b, err := decodeBase64(raw)
	if err != nil {
		l.invalid = append(l.invalid, name+" must be base64")
		return nil
	}
	if len(b) < minLen {
		l.invalid = append(l.invalid, fmt.Sprintf("%s must decode to at least %d bytes", name, minLen))
		return nil
	}
	return b
}

func decodeBase64(s string) ([]byte, error) {
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("not base64")
}

func splitList(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func getEnvOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func parseLogLevel(raw string) slog.Level {
	switch raw {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
