package repository_test

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/testutil"
)

type idemFixture struct {
	tdb   *testutil.TestDB
	clock *clock.Fixed
	store *repository.IdempotencyStore
	runs  atomic.Int32
}

var customer = repository.Scope{Kind: repository.ScopeCustomer, UserID: "usr_customer"}

func newIdemFixture(t *testing.T) *idemFixture {
	t.Helper()
	tdb := testutil.NewTestDB(t)
	adminExec(t, tdb, `CREATE TABLE side_effects (note text NOT NULL);
		GRANT SELECT, INSERT ON side_effects TO schedora_app;`)
	c := clock.NewFixed(time.Date(2027, 1, 15, 6, 0, 0, 0, time.UTC))
	db := repository.NewDB(tdb.PoolAs(t, "schedora_app"), c, nil)
	return &idemFixture{tdb: tdb, clock: c, store: repository.NewIdempotencyStore(db)}
}

func cancelRequest(bookingID, body string) repository.IdempotencyRequest {
	return repository.IdempotencyRequest{
		ActorID: "usr_customer", Operation: "POST /v1/bookings/{booking_id}/cancel", Key: "key-0001-abcdef",
		Method: "POST", Path: "/v1/bookings/" + bookingID + "/cancel", Body: []byte(body),
	}
}

// handler counts runs, writes a side effect and answers with status.
func (f *idemFixture) handler(status int, err error) repository.IdempotentFunc {
	return func(ctx context.Context, tx pgx.Tx) (repository.Response, error) {
		n := f.runs.Add(1)
		if _, e := tx.Exec(ctx, "SELECT pg_sleep(0.05); INSERT INTO side_effects VALUES ('ran')"); e != nil {
			return repository.Response{}, e
		}
		if err != nil {
			return repository.Response{}, err
		}
		body := []byte(`{"success":true,"data":{"run":` + string(rune('0'+n)) + `}}`)
		if status >= 400 {
			body = []byte(`{"success":false,"error":{"code":"X","message":"m"}}`)
		}
		return repository.Response{Status: status, Body: body}, nil
	}
}

func (f *idemFixture) sideEffects(t *testing.T) int {
	t.Helper()
	var n int
	if err := f.tdb.Pool.QueryRow(context.Background(), "SELECT count(*) FROM side_effects").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// S01-AC2: concurrent requests with one key and body run the handler once and
// all get the same response.
func TestConcurrencyIdempotency_SameKeyRunsOnceAndRepliesIdentically(t *testing.T) {
	t.Parallel()
	f := newIdemFixture(t)
	req := cancelRequest("bkg_a", `{"expected_version":1}`)

	const n = 10
	var (
		wg       sync.WaitGroup
		start    = make(chan struct{})
		mu       sync.Mutex
		bodies   [][]byte
		replayed int
	)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			resp, rep, err := f.store.Execute(context.Background(), customer, req, f.handler(200, nil))
			if err != nil {
				t.Errorf("execute: %v", err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if resp.Status != 200 {
				t.Errorf("status %d", resp.Status)
			}
			bodies = append(bodies, resp.Body)
			if rep {
				replayed++
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := f.runs.Load(); got != 1 {
		t.Fatalf("handler ran %d times, want 1", got)
	}
	if got := f.sideEffects(t); got != 1 {
		t.Fatalf("side effects = %d, want 1", got)
	}
	if replayed != n-1 {
		t.Errorf("replayed = %d, want %d", replayed, n-1)
	}
	for _, b := range bodies {
		if !bytes.Equal(b, bodies[0]) {
			t.Fatalf("responses differ: %s vs %s", b, bodies[0])
		}
	}
}

// S01-AC2: a different body, or the same key on another path, is rejected.
func TestIdempotency_ReusedKeyWithDifferentPayloadOrPathIsRejected(t *testing.T) {
	t.Parallel()
	f := newIdemFixture(t)
	ctx := context.Background()
	if _, _, err := f.store.Execute(ctx, customer, cancelRequest("bkg_a", `{"expected_version":1}`), f.handler(200, nil)); err != nil {
		t.Fatal(err)
	}
	for name, req := range map[string]repository.IdempotencyRequest{
		"different body": cancelRequest("bkg_a", `{"expected_version":2}`),
		"different path": cancelRequest("bkg_b", `{"expected_version":1}`),
	} {
		_, _, err := f.store.Execute(ctx, customer, req, f.handler(200, nil))
		if e, ok := errs.As(err); !ok || e.Code != errs.IdempotencyKeyReused {
			t.Errorf("%s: err = %v, want IDEMPOTENCY_KEY_REUSED", name, err)
		}
	}
	if got := f.runs.Load(); got != 1 {
		t.Errorf("handler ran %d times, want 1", got)
	}
	// Equivalent JSON with other key order and spacing is the same payload.
	resp, replayed, err := f.store.Execute(ctx, customer, cancelRequest("bkg_a", `{ "expected_version" : 1 }`), f.handler(200, nil))
	if err != nil || !replayed || resp.Status != 200 {
		t.Errorf("equivalent body: %v replayed=%v status=%d", err, replayed, resp.Status)
	}
}

// S01-AC3: a 409 is stored and replayed (its writes discarded); a 500 is not
// stored and the retry runs again.
func TestIdempotency_Stores409AndReruns500(t *testing.T) {
	t.Parallel()
	f := newIdemFixture(t)
	ctx := context.Background()

	req := cancelRequest("bkg_a", `{"expected_version":1}`)
	resp, replayed, err := f.store.Execute(ctx, customer, req, f.handler(409, nil))
	if err != nil || replayed || resp.Status != 409 {
		t.Fatalf("first 409: %v %v %d", err, replayed, resp.Status)
	}
	resp, replayed, err = f.store.Execute(ctx, customer, req, f.handler(200, nil))
	if err != nil || !replayed || resp.Status != 409 {
		t.Fatalf("retry should replay 409: %v %v %d", err, replayed, resp.Status)
	}
	if got := f.sideEffects(t); got != 0 {
		t.Errorf("409 writes kept: %d side effects, want 0", got)
	}

	req2 := cancelRequest("bkg_b", `{"expected_version":1}`)
	req2.Key = "key-0002-abcdef"
	boom := errors.New("database unavailable")
	if _, _, err := f.store.Execute(ctx, customer, req2, f.handler(0, boom)); !errors.Is(err, boom) {
		t.Fatalf("5xx: err = %v, want %v", err, boom)
	}
	resp, replayed, err = f.store.Execute(ctx, customer, req2, f.handler(201, nil))
	if err != nil || replayed || resp.Status != 201 {
		t.Fatalf("retry after 5xx should run again: %v %v %d", err, replayed, resp.Status)
	}
	if got := f.runs.Load(); got != 3 {
		t.Errorf("handler runs = %d, want 3 (409, 500, 201)", got)
	}
	if got := f.sideEffects(t); got != 1 {
		t.Errorf("side effects = %d, want 1 (only the 201)", got)
	}
}

func TestIdempotency_OtherClientErrorsAreNotStored(t *testing.T) {
	t.Parallel()
	f := newIdemFixture(t)
	ctx := context.Background()
	req := cancelRequest("bkg_a", `{}`)
	for i := range 2 {
		resp, replayed, err := f.store.Execute(ctx, customer, req, f.handler(400, nil))
		if err != nil || replayed || resp.Status != 400 {
			t.Fatalf("attempt %d: %v %v %d", i+1, err, replayed, resp.Status)
		}
	}
	if got := f.runs.Load(); got != 2 {
		t.Errorf("handler runs = %d, want 2", got)
	}
}

func TestIdempotency_KeyExpiresAfter24Hours(t *testing.T) {
	t.Parallel()
	f := newIdemFixture(t)
	ctx := context.Background()
	req := cancelRequest("bkg_a", `{}`)
	if _, _, err := f.store.Execute(ctx, customer, req, f.handler(200, nil)); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(24*time.Hour - time.Second)
	if _, replayed, err := f.store.Execute(ctx, customer, req, f.handler(200, nil)); err != nil || !replayed {
		t.Fatalf("before expiry: %v replayed=%v", err, replayed)
	}
	f.clock.Advance(time.Second)
	// After expiry even a different payload is a fresh first use.
	if _, replayed, err := f.store.Execute(ctx, customer, cancelRequest("bkg_a", `{"x":1}`), f.handler(200, nil)); err != nil || replayed {
		t.Fatalf("at expiry: %v replayed=%v", err, replayed)
	}
	if got := f.runs.Load(); got != 2 {
		t.Errorf("handler runs = %d, want 2", got)
	}
}

func TestIdempotency_ValidatesKeyAndBody(t *testing.T) {
	t.Parallel()
	f := newIdemFixture(t)
	tests := []struct {
		name string
		mod  func(*repository.IdempotencyRequest)
		code errs.Code
	}{
		{"missing key", func(r *repository.IdempotencyRequest) { r.Key = "" }, errs.IdempotencyKeyRequired},
		{"short key", func(r *repository.IdempotencyRequest) { r.Key = "1234567" }, errs.ValidationFailed},
		{"invalid json", func(r *repository.IdempotencyRequest) { r.Body = []byte("{") }, errs.ValidationFailed},
	}
	for _, tc := range tests {
		req := cancelRequest("bkg_a", `{}`)
		tc.mod(&req)
		_, _, err := f.store.Execute(context.Background(), customer, req, f.handler(200, nil))
		if e, ok := errs.As(err); !ok || e.Code != tc.code {
			t.Errorf("%s: err = %v, want %s", tc.name, err, tc.code)
		}
	}
	if f.runs.Load() != 0 {
		t.Error("handler ran for an invalid request")
	}
}
