package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/usecase"
)

func demoOn(d *usecase.AuthDeps) { d.DemoSignIn = true }

// addDemoAccount stores the account the way cmd/seed does.
func (h *authHarness) addDemoAccount(t *testing.T, a usecase.DemoAccount) string {
	t.Helper()
	userID := id.New(id.User)
	if _, err := h.ownerPool.Exec(context.Background(), `
		WITH u AS (INSERT INTO users (id, display_name, totp_secret_enc, totp_enrolled_at) VALUES ($1, $2, '\x01', now()) RETURNING id)
		INSERT INTO identities (id, user_id, provider, subject, last_sign_in_at) SELECT $3, id, 'telegram', $4, now() FROM u`,
		userID, a.DisplayName, id.New(id.Identity), a.Subject); err != nil {
		t.Fatal(err)
	}
	return userID
}

func (h *authHarness) demoAccounts(t *testing.T) []usecase.DemoAccount {
	t.Helper()
	resp, env := h.doAPI(t, h.newClient(t), http.MethodGet, "/v1/auth/demo", "")
	var out items[usecase.DemoAccount]
	if err := json.Unmarshal(env.Data, &out); err != nil || resp.StatusCode != http.StatusOK || out.Items == nil {
		t.Fatalf("GET /v1/auth/demo = %d %s (%v)", resp.StatusCode, env.Data, err)
	}
	return out.Items
}

func TestDemoSignIn_IsClosedUnlessSwitchedOn(t *testing.T) {
	t.Parallel()
	h := newAuthHarness(t)
	h.addDemoAccount(t, usecase.DemoAdmin)
	if got := h.demoAccounts(t); len(got) != 0 {
		t.Errorf("accounts = %+v, want none", got)
	}
	resp, env := h.doAPI(t, h.newClient(t), http.MethodPost, "/v1/auth/demo", `{"account":"admin"}`)
	expectError(t, "demo sign-in while off", resp.StatusCode, env, 404, "NOT_FOUND")
	if len(resp.Cookies()) != 0 {
		t.Error("a refused demo sign-in set cookies")
	}
}

func TestDemoSignIn_OpensAPartOfTheApp(t *testing.T) {
	t.Parallel()
	h := newAuthHarness(t, demoOn)
	owner := h.addDemoAccount(t, usecase.DemoOwner)
	h.addDemoAccount(t, usecase.DemoFrontDesk)
	// Only accounts that exist are offered.
	if got := h.demoAccounts(t); len(got) != 2 || got[0].ID != "owner" || got[1].ID != "front_desk" || got[0].Subject != "" {
		t.Fatalf("accounts = %+v", got)
	}

	client := h.newClient(t)
	if resp, env := h.doAPI(t, client, http.MethodPost, "/v1/auth/demo", `{"account":"owner"}`); resp.StatusCode != http.StatusOK {
		t.Fatalf("sign in as the owner = %d %+v", resp.StatusCode, env.Error)
	}
	resp, env := h.doAPI(t, client, http.MethodGet, "/v1/me", "")
	var me idOnly
	if err := json.Unmarshal(env.Data, &me); err != nil || resp.StatusCode != http.StatusOK || me.ID != owner {
		t.Fatalf("GET /v1/me = %d %s, want %s", resp.StatusCode, env.Data, owner)
	}
	// Two-step verification counts as done, also after the session is renewed.
	for _, step := range []string{"signed in", "renewed"} {
		if resp, env := h.doAPI(t, client, http.MethodGet, "/v1/test/owner-area", ""); resp.StatusCode != http.StatusOK {
			t.Errorf("owner area once %s = %d %+v", step, resp.StatusCode, env.Error)
		}
		h.doAPI(t, client, http.MethodPost, "/v1/auth/refresh", "")
	}

	// The front desk needs no second step, so its session gets none.
	desk := h.newClient(t)
	h.doAPI(t, desk, http.MethodPost, "/v1/auth/demo", `{"account":"front_desk"}`)
	resp, env = h.doAPI(t, desk, http.MethodGet, "/v1/test/owner-area", "")
	expectError(t, "front desk in the owner area", resp.StatusCode, env, 401, "MFA_REQUIRED")
}

func TestDemoSignIn_NeverCreatesAnAccount(t *testing.T) {
	t.Parallel()
	h := newAuthHarness(t, demoOn)
	for _, account := range []string{"admin", "someone", ""} {
		resp, env := h.doAPI(t, h.newClient(t), http.MethodPost, "/v1/auth/demo", `{"account":"`+account+`"}`)
		expectError(t, "demo account "+account, resp.StatusCode, env, 404, "NOT_FOUND")
	}
	var users int
	if err := h.ownerPool.QueryRow(context.Background(), `SELECT count(*) FROM users`).Scan(&users); err != nil || users != 0 {
		t.Errorf("users = %d (%v), want 0", users, err)
	}
}
