package worker_test

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/metrics"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/testutil"
	"github.com/schedora/schedora/internal/worker"
)

var start = time.Date(2027, 1, 15, 6, 0, 0, 0, time.UTC)

type outboxFixture struct {
	tdb      *testutil.TestDB
	clock    *clock.Fixed
	appDB    *repository.DB
	workerDB *repository.DB
	writer   *repository.OutboxWriter
	metrics  *metrics.App
}

func newOutboxFixture(t *testing.T) *outboxFixture {
	t.Helper()
	tdb := testutil.NewTestDB(t)
	c := clock.NewFixed(start)
	m := metrics.NewApp()
	return &outboxFixture{
		tdb: tdb, clock: c, metrics: m,
		appDB:    repository.NewDB(tdb.PoolAs(t, "schedora_app"), c, nil),
		workerDB: repository.NewDB(tdb.PoolAs(t, "schedora_worker"), c, m),
		writer:   repository.NewOutboxWriter(c),
	}
}

func (f *outboxFixture) dispatcher() *worker.OutboxDispatcher {
	return worker.NewOutboxDispatcher(f.workerDB, slog.New(slog.DiscardHandler), f.metrics)
}

// write adds n events in one app-role transaction; fail rolls it back.
func (f *outboxFixture) write(t *testing.T, n int, fail bool) []string {
	t.Helper()
	var ids []string
	errRollback := errors.New("roll back")
	err := f.appDB.InTx(context.Background(), repository.Scope{Kind: repository.ScopeCustomer, UserID: "usr_a"},
		func(ctx context.Context, tx pgx.Tx) error {
			ids = ids[:0]
			for range n {
				evtID, err := f.writer.Write(ctx, tx, "booking", "bkg_a", nil, "test.event", map[string]any{"n": 1})
				if err != nil {
					return err
				}
				ids = append(ids, evtID)
			}
			if fail {
				return errRollback
			}
			return nil
		})
	if fail && !errors.Is(err, errRollback) {
		t.Fatalf("expected rollback, got %v", err)
	}
	if !fail && err != nil {
		t.Fatal(err)
	}
	return ids
}

func (f *outboxFixture) statusCounts(t *testing.T) map[string]int {
	t.Helper()
	rows, err := f.tdb.Pool.Query(context.Background(), "SELECT status, count(*) FROM outbox_events GROUP BY status")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var s string
		var n int
		if err := rows.Scan(&s, &n); err != nil {
			t.Fatal(err)
		}
		out[s] = n
	}
	return out
}

type recorder struct {
	mu   sync.Mutex
	seen map[string]int
}

func (r *recorder) handle(_ context.Context, _ pgx.Tx, ev repository.OutboxEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seen[ev.ID]++
	return nil
}

// S01-AC5, first half: an event written in a rolled-back transaction is never
// dispatched.
func TestOutbox_RolledBackEventIsNeverDispatched(t *testing.T) {
	t.Parallel()
	f := newOutboxFixture(t)
	f.write(t, 3, true)

	rec := &recorder{seen: map[string]int{}}
	d := f.dispatcher()
	d.Register("test.event", rec.handle)
	n, err := d.RunOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 || len(rec.seen) != 0 {
		t.Fatalf("dispatched %d events, handler saw %d; want 0", n, len(rec.seen))
	}
	if got := f.statusCounts(t); len(got) != 0 {
		t.Fatalf("rows = %v, want none", got)
	}
}

// S01-AC5, second half: committed events are dispatched exactly once even
// with two workers running.
func TestConcurrencyOutbox_TwoWorkersDispatchEachEventExactlyOnce(t *testing.T) {
	t.Parallel()
	f := newOutboxFixture(t)
	ids := f.write(t, 250, false)

	rec := &recorder{seen: map[string]int{}}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		d := f.dispatcher()
		d.Register("test.event", rec.handle)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				n, err := d.RunOnce(context.Background())
				if err != nil {
					errs <- err
					return
				}
				if n == 0 {
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	if len(rec.seen) != len(ids) {
		t.Fatalf("handler saw %d events, want %d", len(rec.seen), len(ids))
	}
	for _, evtID := range ids {
		if rec.seen[evtID] != 1 {
			t.Fatalf("event %s dispatched %d times", evtID, rec.seen[evtID])
		}
	}
	if got := f.statusCounts(t); got["processed"] != 250 || len(got) != 1 {
		t.Fatalf("status counts = %v, want 250 processed", got)
	}
	if got := f.metrics.OutboxEvents.Value("processed"); got != 250 {
		t.Errorf("processed metric = %v, want 250", got)
	}
}

// A worker that dies between claiming and committing loses nothing: its
// locks are released and the events are dispatched once afterwards.
func TestOutbox_WorkerCrashBetweenClaimAndCommitRedelivers(t *testing.T) {
	t.Parallel()
	f := newOutboxFixture(t)
	ids := f.write(t, 5, false)
	ctx := context.Background()

	crashed, err := f.workerDB.Pool().Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := crashed.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := repository.OutboxQueue{}.Claim(ctx, tx, f.clock.Now(), 100)
	if err != nil || len(claimed) != 5 {
		t.Fatalf("crashing worker claimed %d: %v", len(claimed), err)
	}

	// While the crashed worker holds the locks, another worker skips them.
	rec := &recorder{seen: map[string]int{}}
	d := f.dispatcher()
	d.Register("test.event", rec.handle)
	if n, err := d.RunOnce(ctx); err != nil || n != 0 {
		t.Fatalf("locked events dispatched: n=%d err=%v", n, err)
	}

	// Kill the connection without commit or rollback.
	if err := crashed.Conn().Close(ctx); err != nil {
		t.Fatal(err)
	}
	crashed.Release()

	if n, err := d.RunOnce(ctx); err != nil || n != 5 {
		t.Fatalf("after crash: n=%d err=%v, want 5", n, err)
	}
	for _, evtID := range ids {
		if rec.seen[evtID] != 1 {
			t.Fatalf("event %s dispatched %d times", evtID, rec.seen[evtID])
		}
	}
}

func TestOutbox_FailingHandlerBacksOffThenFails(t *testing.T) {
	t.Parallel()
	f := newOutboxFixture(t)
	f.write(t, 1, false)
	ctx := context.Background()

	d := f.dispatcher()
	d.Register("test.event", func(ctx context.Context, tx pgx.Tx, _ repository.OutboxEvent) error {
		// The handler's own writes must be undone when it fails.
		if _, err := tx.Exec(ctx, "UPDATE outbox_events SET aggregate_id = 'changed'"); err != nil {
			return err
		}
		return errors.New("render failed for +251911234567")
	})

	for i, wait := range worker.DefaultBackoff {
		if n, err := d.RunOnce(ctx); err != nil || n != 1 {
			t.Fatalf("attempt %d: n=%d err=%v", i+1, n, err)
		}
		// Not due again until the backoff has passed.
		f.clock.Advance(wait - time.Second)
		if n, _ := d.RunOnce(ctx); n != 0 {
			t.Fatalf("attempt %d: retried before backoff", i+1)
		}
		f.clock.Advance(time.Second)
	}
	if n, err := d.RunOnce(ctx); err != nil || n != 1 {
		t.Fatalf("final attempt: n=%d err=%v", n, err)
	}

	var status, lastError, aggregateID string
	var attempts int
	if err := f.tdb.Pool.QueryRow(ctx, "SELECT status, attempts, last_error, aggregate_id FROM outbox_events").
		Scan(&status, &attempts, &lastError, &aggregateID); err != nil {
		t.Fatal(err)
	}
	if status != "failed" || attempts != worker.DefaultMaxAttempts {
		t.Errorf("status=%s attempts=%d, want failed after %d", status, attempts, worker.DefaultMaxAttempts)
	}
	if lastError != "render failed for ***567" {
		t.Errorf("last_error = %q, want phone masked", lastError)
	}
	if aggregateID != "bkg_a" {
		t.Errorf("handler write survived its failure: aggregate_id = %s", aggregateID)
	}
	if got := f.metrics.OutboxEvents.Value("retry"); got != 4 {
		t.Errorf("retry metric = %v, want 4", got)
	}
}

func TestOutbox_LagMetricTracksOldestDueEvent(t *testing.T) {
	t.Parallel()
	f := newOutboxFixture(t)
	f.write(t, 1, false)
	f.clock.Advance(90 * time.Second)
	ctx := context.Background()

	// Another worker holds the event, so this run claims nothing and the
	// event stays due: lag is its age.
	held, err := f.workerDB.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback(ctx) }()
	if got, err := (repository.OutboxQueue{}).Claim(ctx, held, f.clock.Now(), 1); err != nil || len(got) != 1 {
		t.Fatalf("hold event: %d %v", len(got), err)
	}

	if n, err := f.dispatcher().RunOnce(ctx); err != nil || n != 0 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if got := f.metrics.OutboxLagSeconds.Value(); got != 90 {
		t.Errorf("lag = %v, want 90", got)
	}
}
