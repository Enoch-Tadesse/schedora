package server_test

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/schedora/schedora/internal/testutil/fakeoidc/server"
)

// The Continue form can sign in as another account, so one E2E run can use
// several users (S04-AC6: an owner and a receptionist).
func TestAuthorizeForm_SignsInAsTheSubjectTyped(t *testing.T) {
	prov, err := server.New(server.Config{})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(prov.Handler())
	t.Cleanup(srv.Close)

	page, err := http.Get(srv.URL + "/authorize?client_id=c&redirect_uri=http://app/cb&state=s&scope=openid+phone")
	if err != nil {
		t.Fatal(err)
	}
	html, _ := io.ReadAll(page.Body)
	_ = page.Body.Close()
	if !strings.Contains(string(html), `name="sub" value="tg_100001"`) {
		t.Fatalf("form has no prefilled subject input: %s", html)
	}

	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.PostForm(srv.URL+"/authorize", url.Values{
		"client_id": {"c"}, "redirect_uri": {"http://app/cb"}, "state": {"s"},
		"scope": {"openid phone"}, "sub": {"tg_e2e_42"}, "name": {"Meron Tadesse"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	loc, err := url.Parse(resp.Header.Get("Location"))
	if err != nil || loc.Query().Get("code") == "" {
		t.Fatalf("redirect %q has no code", resp.Header.Get("Location"))
	}

	tok, err := http.PostForm(srv.URL+"/token", url.Values{"code": {loc.Query().Get("code")}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tok.Body.Close() }()
	var body struct {
		IDToken string `json:"id_token"`
	}
	if err := json.NewDecoder(tok.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(body.IDToken, ".")
	if len(parts) != 3 {
		t.Fatalf("id_token = %q", body.IDToken)
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var claims map[string]any
	if err := json.Unmarshal(raw, &claims); err != nil {
		t.Fatal(err)
	}
	if claims["sub"] != "tg_e2e_42" || claims["name"] != "Meron Tadesse" {
		t.Fatalf("claims sub=%v name=%v, want the typed account", claims["sub"], claims["name"])
	}
}

// A demo button wins over the prefilled fields next to it.
func TestAuthorizeForm_SignsInAsADemoAccount(t *testing.T) {
	prov, err := server.New(server.Config{})
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{
		"client_id": {"c"}, "redirect_uri": {"http://app/cb"}, "state": {"s"}, "scope": {"openid phone"},
		"sub": {"tg_100001"}, "name": {"Abebe Kebede"}, "account": {server.DemoCustomer.Subject},
	}
	ask := func(method, target string, body url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		prov.Handler().ServeHTTP(rec, req)
		return rec
	}
	loc, err := url.Parse(ask(http.MethodPost, "/authorize", form).Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	var token struct {
		IDToken string `json:"id_token"`
	}
	if err := json.Unmarshal(ask(http.MethodPost, "/token", url.Values{"code": {loc.Query().Get("code")}}).Body.Bytes(), &token); err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.Split(token.IDToken+"..", ".")[1])
	if err != nil {
		t.Fatal(err)
	}
	if got := string(raw); !strings.Contains(got, server.DemoCustomer.Subject) || !strings.Contains(got, server.DemoCustomer.Name) || strings.Contains(got, "Abebe") {
		t.Errorf("claims = %s", got)
	}

	page := ask(http.MethodGet, "/code", nil).Body.String()
	now := time.Now()
	for _, at := range []time.Time{now, now.Add(-30 * time.Second)} { // a new step may just have begun
		if code, err := totp.GenerateCode(server.DemoTOTPSecret, at); err == nil && strings.Contains(page, code) {
			return
		}
	}
	t.Error("the code page does not show the current code")
}

func TestAuthorize_ReturnsOnlyToItsOwnHostWhenPublic(t *testing.T) {
	prov, err := server.New(server.Config{Issuer: "https://demo.example/demo-sign-in"})
	if err != nil {
		t.Fatal(err)
	}
	for redirect, want := range map[string]int{
		"https://demo.example/v1/auth/google/callback":  http.StatusFound,
		"http://localhost:5173/v1/auth/google/callback": http.StatusFound,
		"https://phishing.example/":                     http.StatusBadRequest,
		"https://demo.example.phishing.example/":        http.StatusBadRequest,
		"https://demo.example@phishing.example/":        http.StatusBadRequest,
		"//phishing.example/":                           http.StatusBadRequest,
		"javascript://demo.example/%0aalert(1)":         http.StatusBadRequest,
	} {
		q := url.Values{"client_id": {"c"}, "state": {"s"}, "auto": {"1"}, "redirect_uri": {redirect}}
		get := httptest.NewRecorder()
		prov.Handler().ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/authorize?"+q.Encode(), nil))
		req := httptest.NewRequest(http.MethodPost, "/authorize", strings.NewReader(q.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		post := httptest.NewRecorder()
		prov.Handler().ServeHTTP(post, req)
		if get.Code != want || (post.Code == http.StatusBadRequest) != (want == http.StatusBadRequest) {
			t.Errorf("%s: GET %d, POST %d, want %d", redirect, get.Code, post.Code, want)
		}
	}
}

// The pages link to these by relative addresses, also behind a path prefix.
func TestPages_ServeTheirStyleAndFont(t *testing.T) {
	prov, err := server.New(server.Config{})
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"/style.css": "text/css", "/onest-latin.woff2": "font/woff2"} {
		rec := httptest.NewRecorder()
		prov.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if got := rec.Header().Get("Content-Type"); rec.Code != http.StatusOK || !strings.HasPrefix(got, want) {
			t.Errorf("%s: %d %q, want %q", path, rec.Code, got, want)
		}
	}
}
