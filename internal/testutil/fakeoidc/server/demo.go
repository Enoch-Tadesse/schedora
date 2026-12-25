package server

import (
	_ "embed"
	"html/template"
	"net/http"
	"time"

	"github.com/pquerna/otp/totp"
)

// DemoPersona is an account of "seed demo", offered on the sign-in page.
type DemoPersona struct {
	Persona
	// Sees says which part of the app the account opens.
	Sees string
}

// DemoCustomer is the demo's customer, with past and coming appointments.
var DemoCustomer = Persona{Subject: "tg_100004", Name: "Rahel Tesfaye", PhoneE164: "+251900000100", PhoneVerified: true}

// DemoPersonas has one account for each part of the app.
var DemoPersonas = []DemoPersona{
	{DemoCustomer, "Customer"},
	{DefaultTelegramPersona, "Business owner"},
	{Persona{Subject: "tg_100002", Name: "Meron Alemu", PhoneE164: "+251911234568", PhoneVerified: true}, "Front desk"},
	{Persona{Subject: "tg_100003", Name: "Tsion Girma"}, "Platform admin"},
}

// DemoTOTPSecret is the two-step secret of the demo's owner and admin. It is
// public on purpose and exists only where the demo is loaded.
const DemoTOTPSecret = "KNRWQZLEN5ZGCRDFNVXVGZLDOJSXI2LP" // #nosec G101 -- see above

func demoPersona(subject string) (Persona, bool) {
	for _, d := range DemoPersonas {
		if d.Subject == subject {
			return d.Persona, true
		}
	}
	return Persona{}, false
}

var (
	//go:embed sign-in.html
	signInHTML string
	signInPage = template.Must(template.New("sign-in").Parse(signInHTML))

	//go:embed code.html
	codeHTML string
	codePage = template.Must(template.New("code").Parse(codeHTML))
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
