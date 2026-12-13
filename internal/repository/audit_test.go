package repository_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/testutil"
)

func TestAudit_WritesRedactedEntry(t *testing.T) {
	t.Parallel()
	tdb := testutil.NewTestDB(t)
	db := repository.NewDB(tdb.PoolAs(t, "schedora_app"), clock.System{}, nil)
	w := repository.NewAuditWriter(clock.System{})
	ctx := context.Background()
	scope := repository.Scope{Kind: repository.ScopeProvider, UserID: "usr_owner", ProviderID: "prv_a"}

	var audID string
	err := db.InTx(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		audID, err = w.Write(ctx, tx, repository.AuditEntry{
			ActorUserID: "usr_owner", ActorRole: "owner", ProviderID: "prv_a",
			Action: "member.invited", TargetType: "member_invite", TargetID: "inv_1",
			After:     map[string]any{"phone": "+251911234567", "invite_token": "secret-value", "role": "staff"},
			RequestID: "req-1",
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var after string
	if err := tdb.Pool.QueryRow(ctx, "SELECT after::text FROM audit_log WHERE id = $1", audID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	const want = `{"role": "staff", "phone": "***567", "invite_token": "[redacted]"}`
	if after != want {
		t.Errorf("after = %s, want %s", after, want)
	}
}

// S01-AC8: the application role cannot UPDATE or DELETE audit_log rows.
func TestAudit_AppRoleCannotUpdateOrDelete(t *testing.T) {
	t.Parallel()
	tdb := testutil.NewTestDB(t)
	adminExec(t, tdb, `INSERT INTO audit_log (id, actor_role, provider_id, action, target_type, target_id)
		VALUES ('aud_00000000000000000001', 'admin', 'prv_a', 'x', 'y', 'z')`)
	db := repository.NewDB(tdb.PoolAs(t, "schedora_app"), clock.System{}, nil)
	admin := repository.Scope{Kind: repository.ScopeAdmin, UserID: "usr_admin"}

	for _, sql := range []string{
		"UPDATE audit_log SET action = 'tampered'",
		"DELETE FROM audit_log",
		"TRUNCATE audit_log",
	} {
		err := db.InTx(context.Background(), admin, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, sql)
			return err
		})
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Errorf("%s: err = %v, want insufficient_privilege (42501)", sql, err)
		}
	}
}

func TestAudit_RLSLimitsReadsAndWritesToScope(t *testing.T) {
	t.Parallel()
	tdb := testutil.NewTestDB(t)
	adminExec(t, tdb, `INSERT INTO audit_log (id, actor_role, provider_id, action, target_type, target_id) VALUES
		('aud_00000000000000000001', 'owner', 'prv_a', 'x', 'y', 'z'),
		('aud_00000000000000000002', 'owner', 'prv_b', 'x', 'y', 'z'),
		('aud_00000000000000000003', 'admin', NULL, 'x', 'y', 'z')`)
	db := repository.NewDB(tdb.PoolAs(t, "schedora_app"), clock.System{}, nil)
	ctx := context.Background()

	count := func(scope repository.Scope) int {
		t.Helper()
		var n int
		if err := db.InTx(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT count(*) FROM audit_log").Scan(&n)
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	provA := repository.Scope{Kind: repository.ScopeProvider, UserID: "usr_a", ProviderID: "prv_a"}
	if got := count(provA); got != 1 {
		t.Errorf("provider prv_a sees %d rows, want 1", got)
	}
	if got := count(repository.Scope{Kind: repository.ScopeCustomer, UserID: "usr_c"}); got != 0 {
		t.Errorf("customer sees %d rows, want 0", got)
	}
	if got := count(repository.Scope{Kind: repository.ScopeAdmin, UserID: "usr_admin"}); got != 3 {
		t.Errorf("admin sees %d rows, want 3", got)
	}

	w := repository.NewAuditWriter(clock.System{})
	err := db.InTx(ctx, provA, func(ctx context.Context, tx pgx.Tx) error {
		_, err := w.Write(ctx, tx, repository.AuditEntry{
			ActorUserID: "usr_a", ActorRole: "owner", ProviderID: "prv_b",
			Action: "x", TargetType: "y", TargetID: "z",
		})
		return err
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Errorf("writing another provider's audit row: err = %v, want RLS violation (42501)", err)
	}
}
