// Package admin embeds the built Admin and serves it at /admin/ (single-port :8099)
// or / (optional dedicated RUNBOX_ADMIN_ADDR listener).
package admin

import (
	"bytes"
	"embed"
	"net/http"
	"strings"
	"time"
)

//go:embed assets
var bundle embed.FS

// Serve exposes the SPA entry point and its single-level asset directory.
func Serve(w http.ResponseWriter, r *http.Request) { serve(w, r, "'self'") }

// ServeCluster allows direct HTTPS PUTs only on the worker file route.
func ServeCluster(w http.ResponseWriter, r *http.Request) { serve(w, r, "'self' https://*:*/v1/path") }
func serve(w http.ResponseWriter, r *http.Request, connect string) {
	rawPath := r.URL.Path
	if rawPath == "/admin" {
		http.Redirect(w, r, "/admin/", http.StatusFound)
		return
	}
	if strings.HasPrefix(rawPath, "/admin/") {
		rawPath = strings.TrimPrefix(rawPath, "/admin")
	}
	name := strings.TrimPrefix(rawPath, "/")
	switch {
	case name == "":
		name = "index.html"
	case name == "mark.svg" || name == "SHADCN-ADMIN-LICENSE.txt" || name == "MONACO-EDITOR-LICENSE.txt":
	case strings.HasPrefix(name, "assets/") && !strings.ContainsAny(strings.TrimPrefix(name, "assets/"), "/\\"):
	default:
		http.NotFound(w, r)
		return
	}
	data, err := bundle.ReadFile("assets/dist/" + name)
	if err != nil {
		if name == "index.html" {
			http.Error(w, "Runbox Admin was not built. Run npm --prefix admin run build to include the Admin UI.", http.StatusServiceUnavailable)
		} else {
			http.NotFound(w, r)
		}
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; worker-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src "+connect+"; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}
