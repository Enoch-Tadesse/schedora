package usecase_test

import (
	"context"
	"crypto/rand"
	"testing"
	"time"

	domainauth "github.com/schedora/schedora/internal/domain/auth"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/cursor"
	"github.com/schedora/schedora/internal/usecase"
)

func assertErrCode(t *testing.T, err error, want errs.Code) {
	t.Helper()
	de, ok := errs.As(err)
	if !ok || de.Code != want {
		t.Fatalf("got err=%v, want code %s", err, want)
	}
}

func TestAuthService_InputValidation(t *testing.T) {
	t.Parallel()
	clk := clock.NewFixed(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	curSigner, err := cursor.NewSigner(key, clk)
	if err != nil {
		t.Fatal(err)
	}
	svc := usecase.NewAuthService(usecase.AuthDeps{
		Clock:   clk,
		Cursors: curSigner,
	})

	ctx := context.Background()

	_, err = svc.StartAuth(ctx, domainauth.ProviderTelegram, "", "https://evil.com")
	assertErrCode(t, err, errs.ValidationFailed)

	_, err = svc.StartLink(ctx, "usr_1", domainauth.ProviderGoogle, "", "//evil.com")
	assertErrCode(t, err, errs.ValidationFailed)

	_, err = svc.HandleCallback(ctx, usecase.CallbackInput{Provider: domainauth.ProviderTelegram})
	assertErrCode(t, err, errs.OAuthStateInvalid)

	_, err = svc.Refresh(ctx, "")
	assertErrCode(t, err, errs.Unauthenticated)

	err = svc.Logout(ctx, "usr_1", "not-a-uuid")
	assertErrCode(t, err, errs.Unauthenticated)

	_, err = svc.VerifyTOTP(ctx, "usr_1", "11111111-1111-4111-8111-111111111111", "123")
	assertErrCode(t, err, errs.ValidationFailed)

	_, err = svc.RecoverTOTP(ctx, "usr_1", "11111111-1111-4111-8111-111111111111", "short")
	assertErrCode(t, err, errs.TOTPInvalid)

	_, err = svc.ListSessions(ctx, "usr_1", "", "tampered-cursor", 20)
	assertErrCode(t, err, errs.ValidationFailed)

	err = svc.RevokeSession(ctx, "usr_1", "not-a-uuid")
	assertErrCode(t, err, errs.NotFound)
}
