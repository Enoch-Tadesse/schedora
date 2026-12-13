// Package platform provides infrastructure configuration and clients.
package platform

import (
	"log/slog"
	"os"
)

// Config holds process configuration loaded from environment variables.
type Config struct {
	AppEnv        string
	APIAddr       string
	LogLevel      slog.Level
	DatabaseURL   string
	RedisAddr     string
	MinIOEndpoint string
	FakeOIDCURL   string
	FakePushURL   string
}

// LoadConfig reads configuration from environment variables with local defaults.
func LoadConfig() Config {
	return Config{
		AppEnv:        getEnvOrDefault("APP_ENV", "development"),
		APIAddr:       getEnvOrDefault("API_ADDR", ":8080"),
		LogLevel:      parseLogLevel(getEnvOrDefault("LOG_LEVEL", "info")),
		DatabaseURL:   os.Getenv("DATABASE_URL"),
		RedisAddr:     getEnvOrDefault("REDIS_ADDR", "localhost:6379"),
		MinIOEndpoint: getEnvOrDefault("MINIO_ENDPOINT", "localhost:9000"),
		FakeOIDCURL:   getEnvOrDefault("FAKEOIDC_URL", "http://localhost:8090"),
		FakePushURL:   getEnvOrDefault("FAKEPUSH_URL", "http://localhost:8091"),
	}
}

// NewLogger constructs a structured JSON logger writing to stdout.
func NewLogger(level slog.Level) *slog.Logger {
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: level,
	}))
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
