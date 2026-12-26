package platform_test

import (
	"bytes"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/schedora/schedora/internal/platform"
	"github.com/schedora/schedora/internal/platform/push"
)

var baseEnv = map[string]string{
	"DATABASE_URL":  "postgres://localhost/x",
	"REDIS_ADDR":    "localhost:6379",
	"S3_ENDPOINT":   "http://localhost:9000",
	"S3_ACCESS_KEY": "a",
	"S3_SECRET_KEY": "b",
}

func setEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, k := range []string{
		"APP_ENV", "DATABASE_URL", "REDIS_ADDR", "S3_ENDPOINT", "S3_ACCESS_KEY", "S3_SECRET_KEY",
		"CURSOR_SIGNING_KEY", "JWT_SIGNING_KEY", "JWT_PREVIOUS_PUBLIC_KEY",
		"TOTP_ENCRYPTION_KEY", "TOMBSTONE_HMAC_KEY", "NOTIFICATION_KEY", "FAKEPUSH_URL",
		"API_BASE_URL", "WEB_BASE_URL", "FEATURE_VERIFIED_PHONE_REQUIREMENT",
		"CORS_ORIGINS", "VAPID_PUBLIC_KEY", "VAPID_PRIVATE_KEY",
		"VAPID_SUBJECT", "GOOGLE_OIDC_ISSUER", "GOOGLE_OIDC_CLIENT_ID", "GOOGLE_OIDC_CLIENT_SECRET",
		"TELEGRAM_OIDC_ISSUER", "TELEGRAM_OIDC_CLIENT_ID", "TELEGRAM_OIDC_CLIENT_SECRET", "COOKIE_SECURE",
		"SIGNIN_RATE_LIMIT_PER_MINUTE",
	} {
		t.Setenv(k, "")
	}
	for k, v := range env {
		t.Setenv(k, v)
	}
}

func TestLoadConfig_DevelopmentGeneratesMissingSecrets(t *testing.T) {
	setEnv(t, baseEnv)
	cfg, err := platform.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.CursorKey) < 32 || cfg.JWTSigningKey == nil || len(cfg.TOTPEncryptionKey) < 32 || len(cfg.TombstoneHMACKey) < 32 {
		t.Fatal("expected generated cursor, JWT, TOTP and tombstone keys")
	}
	if len(cfg.Warnings) != 6 {
		t.Fatalf("warnings = %v, want 6", cfg.Warnings)
	}
	// The API and the worker load their own configuration and must agree.
	again, err := platform.LoadConfig()
	if err != nil || cfg.Push.Keys.Check() != nil || again.Push != cfg.Push || !bytes.Equal(again.NotificationKey, cfg.NotificationKey) {
		t.Errorf("push keys differ between processes: %v", err)
	}
	if cfg.Push.FakeURL == "" {
		t.Error("development should send pushes to the fake service")
	}
	if cfg.Features.VerifiedPhoneRequirement {
		t.Error("verified_phone_requirement should default to false (OD-02)")
	}
	if cfg.CookieSecure {
		t.Error("cookies should not require HTTPS in development")
	}
}

func TestLoadConfig_ProductionFailsFastListingEveryMissingValue(t *testing.T) {
	env := map[string]string{"APP_ENV": "production"}
	setEnv(t, env)
	_, err := platform.LoadConfig()
	var missing *platform.MissingConfigError
	if !errors.As(err, &missing) {
		t.Fatalf("err = %v, want MissingConfigError", err)
	}
	for _, want := range []string{"DATABASE_URL", "REDIS_ADDR", "S3_SECRET_KEY", "CURSOR_SIGNING_KEY",
		"JWT_SIGNING_KEY", "VAPID_PRIVATE_KEY", "NOTIFICATION_KEY", "GOOGLE_OIDC_CLIENT_ID", "CORS_ORIGINS"} {
		if !slices.Contains(missing.Vars, want) {
			t.Errorf("missing list %v does not include %s", missing.Vars, want)
		}
	}
}

func TestLoadConfig_RejectsPushKeysThatDoNotMatch(t *testing.T) {
	a, _ := push.DeriveKeys([]byte("a"))
	b, _ := push.DeriveKeys([]byte("b"))
	env := map[string]string{"VAPID_PUBLIC_KEY": a.Public, "VAPID_PRIVATE_KEY": b.Private}
	maps.Copy(env, baseEnv)
	setEnv(t, env)
	if _, err := platform.LoadConfig(); err == nil || strings.Contains(err.Error(), b.Private) {
		t.Errorf("err = %v", err)
	}
}

// The fake push service must never be reachable outside development.
func TestLoadConfig_ProductionHasNoFakePush(t *testing.T) {
	setEnv(t, map[string]string{"APP_ENV": "production", "FAKEPUSH_URL": "http://10.0.0.1"})
	if cfg, _ := platform.LoadConfig(); cfg.Push.FakeURL != "" {
		t.Errorf("fake URL in production = %q", cfg.Push.FakeURL)
	}
}

func TestLoadConfig_RejectsShortOrMalformedKeys(t *testing.T) {
	env := map[string]string{"CURSOR_SIGNING_KEY": "c2hvcnQ=", "JWT_SIGNING_KEY": "%%%"}
	for k, v := range baseEnv {
		env[k] = v
	}
	setEnv(t, env)
	if _, err := platform.LoadConfig(); err == nil {
		t.Fatal("expected invalid configuration error")
	}
}

// The sign-in limit is 10 per minute (TSP §6.3). Local stacks and CI may raise
// it because every end-to-end sign-in comes from one address; other
// environments always use 10.
func TestLoadConfig_SigninRateLimitIsRaisableOnlyLocally(t *testing.T) {
	setEnv(t, baseEnv)
	cfg, err := platform.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SigninRateLimitPerMinute != 10 {
		t.Fatalf("default = %d, want 10", cfg.SigninRateLimitPerMinute)
	}

	env := map[string]string{"SIGNIN_RATE_LIMIT_PER_MINUTE": "120"}
	for k, v := range baseEnv {
		env[k] = v
	}
	setEnv(t, env)
	if cfg, err = platform.LoadConfig(); err != nil || cfg.SigninRateLimitPerMinute != 120 {
		t.Fatalf("development = %d, %v; want 120", cfg.SigninRateLimitPerMinute, err)
	}

	env["SIGNIN_RATE_LIMIT_PER_MINUTE"] = "zero"
	setEnv(t, env)
	if _, err = platform.LoadConfig(); err == nil {
		t.Fatal("a non-numeric limit was accepted")
	}

	env["APP_ENV"] = "staging"
	env["SIGNIN_RATE_LIMIT_PER_MINUTE"] = "120"
	setEnv(t, env)
	cfg, _ = platform.LoadConfig()
	if cfg.SigninRateLimitPerMinute != 10 {
		t.Fatalf("staging = %d, want 10", cfg.SigninRateLimitPerMinute)
	}
}

// Two-step secrets are stored encrypted: an API restart must still read them.
func TestLoadConfig_DevelopmentKeysForStoredDataSurviveARestart(t *testing.T) {
	setEnv(t, baseEnv)
	first, err := platform.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	second, err := platform.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.TOTPEncryptionKey, second.TOTPEncryptionKey) || !bytes.Equal(first.TombstoneHMACKey, second.TombstoneHMACKey) ||
		!bytes.Equal(first.NotificationKey, second.NotificationKey) {
		t.Error("a key for stored data changed between two starts")
	}
	if bytes.Equal(first.TOTPEncryptionKey, first.TombstoneHMACKey) {
		t.Error("two purposes share a key")
	}
}

func TestLoadConfig_DemoSignInNeedsADevelopmentEnvironment(t *testing.T) {
	setEnv(t, baseEnv)
	if cfg, err := platform.LoadConfig(); err != nil || cfg.DemoSignIn {
		t.Fatalf("by default: on = %v, err = %v; want it off", cfg.DemoSignIn, err)
	}
	t.Setenv("DEMO_SIGN_IN", "true")
	if cfg, err := platform.LoadConfig(); err != nil || !cfg.DemoSignIn {
		t.Fatalf("in development: on = %v, err = %v; want it on", cfg.DemoSignIn, err)
	}
	for _, env := range []string{platform.EnvStaging, platform.EnvProduction} {
		t.Setenv("APP_ENV", env)
		if _, err := platform.LoadConfig(); err == nil || !strings.Contains(err.Error(), "DEMO_SIGN_IN") {
			t.Errorf("%s: err = %v, want DEMO_SIGN_IN refused", env, err)
		}
	}
}
