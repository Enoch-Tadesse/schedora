package repository_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/metrics"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/testutil"
)

func adminExec(t *testing.T, tdb *testutil.TestDB, sql string) {
	t.Helper()
	if _, err := tdb.Pool.Exec(context.Background(), sql); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

func TestInTx_SetsScopeVariablesLocally(t *testing.T) {
	t.Parallel()
	tdb := testutil.NewTestDB(t)
	db := repository.NewDB(tdb.PoolAs(t, "schedora_app"), clock.System{}, nil)
	ctx := context.Background()

	scope := repository.Scope{Kind: repository.ScopeProvider, UserID: "usr_a", ProviderID: "prv_a", StaffID: "stf_a"}
	err := db.InTx(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
		var s, u, p, st, b *string
		if err := tx.QueryRow(ctx, `SELECT app_scope(), app_current_user_id(), app_current_provider_id(),
			app_current_staff_id(), app_current_booking_id()`).Scan(&s, &u, &p, &st, &b); err != nil {
			return err
		}
		if *s != "provider" || *u != "usr_a" || *p != "prv_a" || *st != "stf_a" || b != nil {
			t.Errorf("scope inside tx = %v %v %v %v %v", *s, *u, *p, *st, b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// SET LOCAL ends with the transaction: a pooled connection keeps nothing.
	conn, err := db.Pool().Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	var leaked *string
	if err := conn.QueryRow(ctx, "SELECT app_current_provider_id()").Scan(&leaked); err != nil {
		t.Fatal(err)
	}
	if leaked != nil {
		t.Errorf("provider_id leaked outside the transaction: %q", *leaked)
	}
}

func TestScopeValidate_RequiresVariablesOfItsKind(t *testing.T) {
	t.Parallel()
	tests := []struct {
		scope repository.Scope
		ok    bool
	}{
		{repository.Scope{Kind: repository.ScopePublic}, true},
		{repository.Scope{Kind: repository.ScopeWorker}, true},
		{repository.Scope{Kind: repository.ScopeCustomer, UserID: "usr_a"}, true},
		{repository.Scope{Kind: repository.ScopeCustomer}, false},
		{repository.Scope{Kind: repository.ScopeProvider, UserID: "usr_a"}, false},
		{repository.Scope{Kind: repository.ScopeProvider, UserID: "usr_a", ProviderID: "prv_a"}, true},
		{repository.Scope{Kind: repository.ScopeToken}, false},
		{repository.Scope{Kind: repository.ScopeToken, BookingID: "bkg_a"}, true},
		{repository.Scope{Kind: repository.ScopeAdmin}, false},
		{repository.Scope{Kind: "superuser"}, false},
	}
	for _, tc := range tests {
		if err := tc.scope.Validate(); (err == nil) != tc.ok {
			t.Errorf("Validate(%+v) = %v, want ok=%v", tc.scope, err, tc.ok)
		}
	}
}

func TestMapError_ClassifiesBySQLState(t *testing.T) {
	t.Parallel()
	tdb := testutil.NewTestDB(t)
	adminExec(t, tdb, `
		CREATE TABLE probe_parent (id text PRIMARY KEY);
		CREATE TABLE probe_child (
			id text PRIMARY KEY,
			parent_id text REFERENCES probe_parent(id),
			slot tstzrange NOT NULL,
			CONSTRAINT probe_child_no_overlap EXCLUDE USING gist (parent_id WITH =, slot WITH &&)
		);
		INSERT INTO probe_parent VALUES ('p1');
		GRANT SELECT, INSERT ON probe_parent, probe_child TO schedora_app;`)
	m := metrics.NewApp()
	db := repository.NewDB(tdb.PoolAs(t, "schedora_app"), clock.System{}, m)
	ctx := context.Background()
	exec := func(sql string) error {
		return db.InTx(ctx, repository.Scope{Kind: repository.ScopePublic}, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, sql)
			return err
		})
	}

	if err := exec(`INSERT INTO probe_child VALUES ('c1', 'p1', '[2027-01-15 06:00Z, 2027-01-15 07:00Z)')`); err != nil {
		t.Fatal(err)
	}
	// Back-to-back half-open ranges do not overlap.
	if err := exec(`INSERT INTO probe_child VALUES ('c2', 'p1', '[2027-01-15 07:00Z, 2027-01-15 08:00Z)')`); err != nil {
		t.Fatalf("adjacent range rejected: %v", err)
	}

	tests := []struct {
		name       string
		sql        string
		kind       repository.Kind
		constraint string
	}{
		{"exclusion", `INSERT INTO probe_child VALUES ('c3', 'p1', '[2027-01-15 06:30Z, 2027-01-15 06:45Z)')`, repository.KindExclusion, "probe_child_no_overlap"},
		{"unique", `INSERT INTO probe_parent VALUES ('p1')`, repository.KindUnique, "probe_parent_pkey"},
		{"foreign key", `INSERT INTO probe_child VALUES ('c4', 'nope', '[2027-01-16 06:00Z, 2027-01-16 07:00Z)')`, repository.KindForeignKey, "probe_child_parent_id_fkey"},
	}
	for _, tc := range tests {
		err := exec(tc.sql)
		var dbErr *repository.Error
		if !errors.As(err, &dbErr) {
			t.Errorf("%s: err %v is not *repository.Error", tc.name, err)
			continue
		}
		if dbErr.Kind != tc.kind || dbErr.Constraint != tc.constraint {
			t.Errorf("%s: got kind %s constraint %q, want %s %q", tc.name, dbErr.Kind, dbErr.Constraint, tc.kind, tc.constraint)
		}
	}
	if got := m.DBConflicts.Value("23P01"); got != 1 {
		t.Errorf("exclusion conflicts metric = %v, want 1", got)
	}
	if got := m.DBConflicts.Value("23505"); got != 1 {
		t.Errorf("unique conflicts metric = %v, want 1", got)
	}
	if _, ok := repository.IsKind(pgx.ErrNoRows, repository.KindUnique); ok {
		t.Error("ErrNoRows classified as unique")
	}
	if err := repository.MapError(pgx.ErrNoRows); !errors.Is(err, repository.ErrNotFound) {
		t.Errorf("MapError(ErrNoRows) = %v, want ErrNotFound", err)
	}
}

// S01-AC4: a transaction that deadlocks is retried and succeeds within 3
// attempts, and the retry metric increments.
func TestConcurrencyInTx_DeadlockIsRetriedAndBothSucceed(t *testing.T) {
	t.Parallel()
	tdb := testutil.NewTestDB(t)
	adminExec(t, tdb, `
		CREATE TABLE deadlock_probe (id int PRIMARY KEY, v int NOT NULL);
		INSERT INTO deadlock_probe VALUES (1, 0), (2, 0);
		GRANT SELECT, UPDATE ON deadlock_probe TO schedora_app;`)
	m := metrics.NewApp()
	db := repository.NewDB(tdb.PoolAs(t, "schedora_app"), clock.System{}, m)
	ctx := context.Background()

	var firstLocks sync.WaitGroup
	firstLocks.Add(2)
	var attempts [2]atomic.Int32
	lockInOrder := func(worker, first, second int) error {
		return db.InTx(ctx, repository.Scope{Kind: repository.ScopePublic}, func(ctx context.Context, tx pgx.Tx) error {
			n := attempts[worker].Add(1)
			if _, err := tx.Exec(ctx, "UPDATE deadlock_probe SET v = v + 1 WHERE id = $1", first); err != nil {
				return err
			}
			if n == 1 {
				// Both transactions hold their first row before taking the second.
				firstLocks.Done()
				firstLocks.Wait()
			}
			_, err := tx.Exec(ctx, "UPDATE deadlock_probe SET v = v + 1 WHERE id = $1", second)
			return err
		})
	}

	errs := make(chan error, 2)
	go func() { errs <- lockInOrder(0, 1, 2) }()
	go func() { errs <- lockInOrder(1, 2, 1) }()
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatalf("transaction failed: %v", err)
		}
	}

	total := attempts[0].Load() + attempts[1].Load()
	if total != 3 {
		t.Errorf("attempts = %d, want 3 (one deadlock victim retried once)", total)
	}
	if got := m.DBRetries.Value("40P01"); got != 1 {
		t.Errorf("deadlock retry metric = %v, want 1", got)
	}
	var v1, v2 int
	if err := tdb.Pool.QueryRow(ctx, "SELECT (SELECT v FROM deadlock_probe WHERE id = 1), (SELECT v FROM deadlock_probe WHERE id = 2)").Scan(&v1, &v2); err != nil {
		t.Fatal(err)
	}
	if v1 != 2 || v2 != 2 {
		t.Errorf("rows = %d, %d; want 2, 2 (each committed transaction updated both)", v1, v2)
	}
}

func TestInTx_DoesNotRetryOtherErrors(t *testing.T) {
	t.Parallel()
	tdb := testutil.NewTestDB(t)
	db := repository.NewDB(tdb.PoolAs(t, "schedora_app"), clock.System{}, nil)
	calls := 0
	err := db.InTx(context.Background(), repository.Scope{Kind: repository.ScopePublic}, func(ctx context.Context, tx pgx.Tx) error {
		calls++
		_, err := tx.Exec(ctx, "SELECT 1/0")
		return err
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "22012" {
		t.Fatalf("err = %v, want division_by_zero", err)
	}
	if calls != 1 {
		t.Errorf("calls = %d, want 1", calls)
	}
}

func TestNewPool_StopsLongStatements(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool, err := repository.NewPool(ctx, testutil.NewTestDB(t).DSN, "schedora_app", 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var pgErr *pgconn.PgError
	if _, err := pool.Exec(ctx, "SELECT pg_sleep(20)"); !errors.As(err, &pgErr) || pgErr.Code != "57014" {
		t.Fatalf("err = %v, want the statement cancelled (57014)", err)
	}
	if _, err := pool.Exec(ctx, "SELECT 1"); err != nil {
		t.Errorf("the connection is not usable afterwards: %v", err)
	}
}
