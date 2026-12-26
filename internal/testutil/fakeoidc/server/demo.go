package server

import (
	"embed"
	"html/template"
	"net/http"
	"time"

	"github.com/pquerna/otp/totp"
)

// DemoTOTPSecret is the two-step secret of the demo's owner and admin. It is
// public on purpose and exists only where the demo is loaded.
const DemoTOTPSecret = "KNRWQZLEN5ZGCRDFNVXVGZLDOJSXI2LP" // #nosec G101 -- see above

var (
	//go:embed sign-in.html
	signInHTML string
	signInPage = template.Must(template.New("sign-in").Parse(signInHTML))

	//go:embed code.html
	codeHTML string
	codePage = template.Must(template.New("code").Parse(codeHTML))

	// The font is a copy of web/public/fonts, under the licence next to it there.
	//go:embed style.css onest-latin.woff2
	assets embed.FS
)

// handleDemoCode shows the demo's current two-step code, as an authenticator
// app would.
func handleDemoCode(w http.ResponseWriter, _ *http.Request) {
	now := time.Now()
	code, err := totp.GenerateCode(DemoTOTPSecret, now)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := codePage.Execute(w, map[string]any{"Code": code, "Left": 30 - now.Unix()%30}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
