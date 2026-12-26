package testutil

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/schedora/schedora/internal/repository"
)

// Images match docker-compose.yml so tests use what developers already pulled.
const (
	redisImage = "redis:7-alpine"
	minioImage = "cgr.dev/chainguard/minio:latest"

	// MinIOAccessKey and MinIOSecretKey are the test container credentials.
	MinIOAccessKey = "schedora-test"
	MinIOSecretKey = "schedora-test-secret" // #nosec G101 -- throwaway test container credential
)

// poolSize lets a test have this many requests in the database at once on any
// machine: by default a pool has one connection per processor.
const poolSize = "&pool_max_conns=12"

// PoolAs opens a pool on the test database that switches to role with SET
// ROLE, so grants and RLS apply as they do for the API (schedora_app) or the
// worker (schedora_worker).
func (db *TestDB) PoolAs(t *testing.T, role string) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := repository.NewPool(ctx, db.DSN+poolSize, role, repository.StatementTimeout)
	if err != nil {
		t.Fatalf("pool as %s: %v", role, err)
	}
	t.Cleanup(pool.Close)
	return pool
}

type sharedService struct {
	once sync.Once
	addr string
	err  error
}

var (
	sharedRedis sharedService
	sharedMinIO sharedService
)

// RedisAddr returns host:port of a Redis container shared by the test binary.
// Tests isolate themselves with unique key prefixes.
func RedisAddr(t *testing.T) string {
	t.Helper()
	sharedRedis.once.Do(func() {
		sharedRedis.addr, sharedRedis.err = startContainer(redisImage, "6379/tcp",
			wait.ForLog("Ready to accept connections").WithStartupTimeout(90*time.Second))
	})
	if sharedRedis.err != nil {
		t.Fatalf("start redis: %v", sharedRedis.err)
	}
	return sharedRedis.addr
}

// MinIOEndpoint returns http://host:port of a MinIO container shared by the
// test binary.
func MinIOEndpoint(t *testing.T) string {
	t.Helper()
	sharedMinIO.once.Do(func() {
		var addr string
		addr, sharedMinIO.err = startContainer(minioImage, "9000/tcp",
			wait.ForHTTP("/minio/health/ready").WithPort("9000/tcp").WithStartupTimeout(90*time.Second),
			testcontainers.WithCmd("server", "/data"),
			testcontainers.WithEnv(map[string]string{
				"MINIO_ROOT_USER":     MinIOAccessKey,
				"MINIO_ROOT_PASSWORD": MinIOSecretKey,
			}),
		)
		sharedMinIO.addr = "http://" + addr
	})
	if sharedMinIO.err != nil {
		t.Fatalf("start minio: %v", sharedMinIO.err)
	}
	return sharedMinIO.addr
}

func startContainer(image, port string, waitFor wait.Strategy, opts ...testcontainers.ContainerCustomizer) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	opts = append(opts,
		testcontainers.WithExposedPorts(port),
		testcontainers.WithWaitStrategy(waitFor),
	)
	ctr, err := testcontainers.Run(ctx, image, opts...)
	if err != nil {
		return "", fmt.Errorf("run %s: %w", image, err)
	}
	addr, err := ctr.PortEndpoint(ctx, port, "")
	if err != nil {
		return "", fmt.Errorf("endpoint of %s: %w", image, err)
	}
	return addr, nil
}
