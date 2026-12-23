package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/infrastructure/cache"
)

func TestAdminUIDisabledAndLoginLimit(t *testing.T) {
	cfg := config.Defaults()
	cfg.AdminEnabled = true
	cfg.AdminUIEnabled = false
	c := cache.Memory()
	defer c.Close()
	app := New(cfg, nil, nil, c, nil)
	request := func(h http.Handler) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "https://admin.example/admin/v1/session", nil)
		req.Header.Set("Origin", "https://admin.example")
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		return out
	}
	if status := request(app.AdminHandler()).Code; status != 404 {
		t.Fatal(status)
	}
	cfg.AdminUIEnabled = true
	app = New(cfg, nil, nil, c, nil)
	h := app.AdminHandler()
	// A wall-clock minute can roll over while the test runs.
	for range 21 {
		out := request(h)
		if out.Code == 429 && out.Header().Get("Retry-After") != "" {
			return
		}
		if out.Code != 401 {
			t.Fatal(out.Code)
		}
	}
	t.Fatal("login attempts not throttled")
}

func TestAdminUIOnlyOnEnabledManagementListener(t *testing.T) {
	cfg := config.Defaults()
	cfg.AdminEnabled = true
	cfg.AdminUIEnabled = true
	c := cache.Memory()
	defer c.Close()
	get := func(h http.Handler, path string) int {
		out := httptest.NewRecorder()
		h.ServeHTTP(out, httptest.NewRequest(http.MethodGet, "https://admin.example"+path, nil))
		return out.Code
	}
	server := New(cfg, nil, nil, c, nil)
	if got := get(server.AdminHandler(), "/"); got != 200 && got != 503 {
		t.Fatal(got)
	}
	cfg.AdminUIEnabled = false
	apiOnly := New(cfg, nil, nil, c, nil).AdminHandler()
	cfg.AdminEnabled = false
	disabled := New(cfg, nil, nil, c, nil).AdminHandler()
	for _, h := range []http.Handler{apiOnly, disabled, server.Handler()} {
		for _, path := range []string{"/", "/mark.svg", "/assets/app.js", "/admin/v1/session"} {
			if status := get(h, path); status != 404 {
				t.Errorf("%s returned %d", path, status)
			}
		}
	}
}
