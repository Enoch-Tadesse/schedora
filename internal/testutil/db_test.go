package testutil_test

import (
	"context"
	"testing"

	"github.com/schedora/schedora/internal/testutil"
)

func TestNewTestDB_IsolatedParallelDatabasesWithExtensions(t *testing.T) {
	t.Parallel()

	t.Run("db_one", func(t *testing.T) {
		t.Parallel()
		db := testutil.NewTestDB(t)
		ctx := context.Background()

		assertExtensionsInstalled(t, ctx, db)

		if _, err := db.Pool.Exec(ctx, "CREATE TABLE isolation_probe (id int)"); err != nil {
			t.Fatalf("create probe table: %v", err)
		}
	})

	t.Run("db_two", func(t *testing.T) {
		t.Parallel()
		db := testutil.NewTestDB(t)
		ctx := context.Background()

		assertExtensionsInstalled(t, ctx, db)

		var exists bool
		err := db.Pool.QueryRow(ctx, "SELECT to_regclass('public.isolation_probe') IS NOT NULL").Scan(&exists)
		if err != nil {
			t.Fatalf("check probe table absence: %v", err)
		}
		if exists {
			t.Fatalf("expected isolated database without isolation_probe table")
		}
	})
}

func assertExtensionsInstalled(t *testing.T, ctx context.Context, db *testutil.TestDB) {
	t.Helper()

	required := []string{"postgis", "btree_gist", "pg_trgm"}
	for _, ext := range required {
		var count int
		err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM pg_extension WHERE extname = $1", ext).Scan(&count)
		if err != nil {
			t.Fatalf("query pg_extension for %s: %v", ext, err)
		}
		if count != 1 {
			t.Fatalf("expected extension %s to be installed, got count=%d", ext, count)
		}
	}
}
