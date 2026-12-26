// Package testutil provides real-PostgreSQL test helpers and development fakes.
package testutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

const postgresImage = "postgis/postgis:17-3.5"

var (
	sharedPGOnce sync.Once
	sharedPGConn string
	sharedPGErr  error
)

// TestDB holds an isolated PostgreSQL database and connection pool for one test.
type TestDB struct {
	Pool *pgxpool.Pool
	DSN  string
	Name string
}

func repoRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "."
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func startSharedPostgres(ctx context.Context) (string, error) {
	sharedPGOnce.Do(func() {
		initScript := filepath.Join(repoRoot(), "internal", "testutil", "postgres-init.sql")
		ctr, err := postgres.Run(
			ctx,
			postgresImage,
			postgres.WithDatabase("postgres"),
			postgres.WithUsername("schedora"),
			postgres.WithPassword("schedora"),
			postgres.WithInitScripts(initScript),
			// Every parallel test opens pools of its own. At the default of 100,
			// a busy machine runs out and requests fail with 500.
			testcontainers.WithCmdArgs("-c", "max_connections=500"),
			testcontainers.WithWaitStrategy(
				wait.ForLog("database system is ready to accept connections").
					WithOccurrence(2).
					WithStartupTimeout(90*time.Second),
			),
		)
		if err != nil {
			sharedPGErr = fmt.Errorf("start postgres container: %w", err)
			return
		}
		connStr, err := ctr.ConnectionString(ctx, "sslmode=disable")
		if err != nil {
			sharedPGErr = fmt.Errorf("get postgres connection string: %w", err)
			return
		}
		sharedPGConn = connStr
	})
	return sharedPGConn, sharedPGErr
}

// NewTestDB creates a fresh isolated database in the shared PostgreSQL container,
// runs all goose migrations, and returns a pgxpool.Pool bound to that database.
func NewTestDB(t *testing.T) *TestDB {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	adminDSN, err := startSharedPostgres(ctx)
	if err != nil {
		t.Fatalf("failed to start shared postgres: %v", err)
	}

	dbName := "test_" + randomHex(t, 8)

	adminConn, err := pgx.Connect(ctx, adminDSN)
	if err != nil {
		t.Fatalf("connect admin postgres: %v", err)
	}
	_, err = adminConn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{dbName}.Sanitize())
	_ = adminConn.Close(ctx)
	if err != nil {
		t.Fatalf("create test database %s: %v", dbName, err)
	}

	testDSN, err := replaceDatabaseInDSN(adminDSN, dbName)
	if err != nil {
		t.Fatalf("build test DSN: %v", err)
	}

	pool, err := pgxpool.New(ctx, testDSN)
	if err != nil {
		t.Fatalf("create pgxpool for %s: %v", dbName, err)
	}

	migrationsDir := filepath.Join(repoRoot(), "migrations")
	sqlDB := stdlib.OpenDBFromPool(pool)
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, os.DirFS(migrationsDir))
	if err != nil {
		_ = sqlDB.Close()
		pool.Close()
		t.Fatalf("create goose provider: %v", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		_ = sqlDB.Close()
		pool.Close()
		t.Fatalf("run goose migrations on %s: %v", dbName, err)
	}
	_ = sqlDB.Close()

	t.Cleanup(func() {
		pool.Close()
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cleanupCancel()
		conn, connErr := pgx.Connect(cleanupCtx, adminDSN)
		if connErr != nil {
			return
		}
		defer func() { _ = conn.Close(cleanupCtx) }()
		_, _ = conn.Exec(cleanupCtx, "DROP DATABASE IF EXISTS "+pgx.Identifier{dbName}.Sanitize()+" WITH (FORCE)")
	})

	return &TestDB{
		Pool: pool,
		DSN:  testDSN,
		Name: dbName,
	}
}

func replaceDatabaseInDSN(dsn, dbName string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", fmt.Errorf("parse dsn: %w", err)
	}
	u.Path = "/" + dbName
	return u.String(), nil
}

func randomHex(t *testing.T, nBytes int) string {
	t.Helper()
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("read random bytes: %v", err)
	}
	return hex.EncodeToString(buf)
}
