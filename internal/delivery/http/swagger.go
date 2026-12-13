package http

import (
	"embed"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
)

// swaggerFiles holds index.html and init.js (committed) and vendor/ (copied
// from swagger-ui-dist by `npm --prefix web run gen:swagger`, not committed).
//
//go:embed swaggerui
var swaggerFiles embed.FS

// mountSwagger serves Swagger UI at /swagger/index.html and the contract at
// /swagger/openapi.json, built from the spec embedded by oapi-codegen.
func mountSwagger(r chi.Router, logger *slog.Logger) {
	sub, err := fs.Sub(swaggerFiles, "swaggerui")
	if err != nil {
		panic(err) // the embedded directory always exists
	}
	files := http.StripPrefix("/swagger/", http.FileServerFS(sub))

	r.Get("/swagger", func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, "/swagger/index.html", http.StatusMovedPermanently)
	})
	r.Get("/swagger/openapi.json", func(w http.ResponseWriter, req *http.Request) {
		spec, err := GetSwagger()
		if err != nil {
			WriteError(w, req, logger, err)
			return
		}
		body, err := json.Marshal(spec)
		if err != nil {
			WriteError(w, req, logger, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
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
