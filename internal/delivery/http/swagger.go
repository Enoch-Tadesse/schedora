package http

import (
	"embed"
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/schedora/schedora/api"
)

// swaggerFiles holds index.html and init.js (committed) and vendor/ (copied
// from swagger-ui-dist by `npm --prefix web run gen:swagger`, not committed).
//
//go:embed swaggerui
var swaggerFiles embed.FS

// swaggerPolicy allows the inline styles and data: icons that Swagger UI uses.
const swaggerPolicy = "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; base-uri 'none'; frame-ancestors 'none'"

// mountSwagger serves Swagger UI at /swagger/index.html and the contract,
// api/openapi.yaml byte for byte, at /swagger/openapi.yaml.
func mountSwagger(r chi.Router, logger *slog.Logger) {
	sub, err := fs.Sub(swaggerFiles, "swaggerui")
	if err != nil {
		panic(err) // the embedded directory always exists
	}
	files := http.StripPrefix("/swagger/", http.FileServerFS(sub))
	r = r.With(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Content-Security-Policy", swaggerPolicy)
			next.ServeHTTP(w, req)
		})
	})

	r.Get("/swagger", func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, "/swagger/index.html", http.StatusMovedPermanently)
	})
	r.Get("/swagger/openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write(api.OpenAPIYAML())
	})
	r.Get("/swagger/*", func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/swagger/" {
			http.Redirect(w, req, "/swagger/index.html", http.StatusMovedPermanently)
			return
		}
		// FileServer redirects any */index.html to ./; write the page directly.
		if req.URL.Path == "/swagger/index.html" {
			page, err := fs.ReadFile(sub, "index.html")
			if err != nil {
				WriteError(w, req, logger, err)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(page)
			return
		}
		files.ServeHTTP(w, req)
	})
}
