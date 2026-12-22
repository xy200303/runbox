package console

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAssets(t *testing.T) {
	get := func(path string) *httptest.ResponseRecorder {
		resp := httptest.NewRecorder()
		Serve(resp, httptest.NewRequest(http.MethodGet, "https://admin.example"+path, nil))
		return resp
	}
	for _, path := range []string{"/assets/README.txt", "/index.html", "/src/main.tsx", "/assets/dist/index.html", "/assets/missing.js", "/admin/v1/settings"} {
		if got := get(path).Code; got != http.StatusNotFound {
			t.Errorf("%s returned %d", path, got)
		}
	}
	index := get("/")
	if _, err := bundle.ReadFile("assets/dist/index.html"); err != nil {
		if index.Code != http.StatusServiceUnavailable {
			t.Fatalf("unexpected unbuilt status: %d", index.Code)
		}
		return
	}
	if index.Code != http.StatusOK || !strings.Contains(index.Body.String(), "/assets/") || !strings.Contains(index.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("invalid console response, status %d", index.Code)
	}
	if got := get("/mark.svg"); got.Code != 200 || !strings.Contains(got.Header().Get("Content-Type"), "image/svg+xml") {
		t.Fatal("missing logo")
	}
}
