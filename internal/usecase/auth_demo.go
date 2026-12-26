package usecase

import (
	"context"

	"github.com/jackc/pgx/v5"

	domainauth "github.com/schedora/schedora/internal/domain/auth"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/oidc"
	"github.com/schedora/schedora/internal/repository"
)

// DemoAccount is an account of "seed demo" that anyone may use where the demo
// sign-in is switched on.
type DemoAccount struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Part        string `json:"part"` // the part of the app it opens
	HomePath    string `json:"home_path"`
	Subject     string `json:"-"` // Telegram subject
	Phone       string `json:"-"`
	needsMFA    bool
}

// The demo has one account for each part of the app.
var (
	DemoCustomer  = DemoAccount{ID: "customer", DisplayName: "Rahel Tesfaye", Part: "Customer", HomePath: "/", Subject: "tg_100004", Phone: "+251900000100"}
	DemoOwner     = DemoAccount{ID: "owner", DisplayName: "Abebe Kebede", Part: "Business owner", HomePath: "/business/calendar", Subject: "tg_100001", Phone: "+251911234567", needsMFA: true}
	DemoFrontDesk = DemoAccount{ID: "front_desk", DisplayName: "Meron Alemu", Part: "Front desk", HomePath: "/business/calendar", Subject: "tg_100002", Phone: "+251911234568"}
	DemoAdmin     = DemoAccount{ID: "admin", DisplayName: "Tsion Girma", Part: "Platform admin", HomePath: "/admin", Subject: "tg_100003", needsMFA: true}

	demoAccounts = []DemoAccount{DemoCustomer, DemoOwner, DemoFrontDesk, DemoAdmin}
)

// DemoAccounts lists the accounts the sign-in page offers: those the demo data
// has put into the database, and none unless the demo sign-in is on.
func (s *AuthService) DemoAccounts(ctx context.Context) ([]DemoAccount, error) {
	out := []DemoAccount{}
	if !s.d.DemoSignIn {
		return out, nil
	}
	err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopePublic}, func(ctx context.Context, tx pgx.Tx) error {
		out = out[:0]
		for _, a := range demoAccounts {
			_, err := repository.LookupIdentityUserID(ctx, tx, string(domainauth.ProviderTelegram), a.Subject)
			if err == nil {
				out = append(out, a)
			} else if !isNotFound(err) {
				return err
			}
		}
		return nil
	})
	return out, err
}

// SignInDemo opens a session of a demo account without a sign-in provider. The
// session counts as verified in two steps, because nobody holds the phone. It
// never creates an account: without the demo data there is nothing to open.
func (s *AuthService) SignInDemo(ctx context.Context, accountID, remoteIP, userAgent string) (TokenPair, error) {
	accounts, err := s.DemoAccounts(ctx)
	if err != nil {
		return TokenPair{}, err
	}
	for _, a := range accounts {
		if a.ID != accountID {
			continue
		}
		res, err := s.signInWithClaims(ctx, signIn{
			provider:    domainauth.ProviderTelegram,
			claims:      oidc.Claims{Subject: a.Subject, DisplayName: a.DisplayName, PhoneE164: a.Phone, PhoneVerified: a.Phone != ""},
			remoteIP:    remoteIP,
			userAgent:   userAgent,
			mfaVerified: a.needsMFA,
		}, s.d.Clock.Now())
		return res.Tokens, err
	}
	return TokenPair{}, errs.New(errs.NotFound)
}
