package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/sdk/go"
)

func TestAuthentication(t *testing.T) {
	ts, _, _, _ := newTestServer(t, nil)
	body := `{"command":"echo hi"}`

	for name, headers := range map[string]map[string]string{
		"missing token":    {},
		"wrong token":      {"Authorization": "Bearer nope"},
		"legacy X-API-Key": {"X-API-Key": "test-key"},
	} {
		request, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/exec", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Runbox-Identity", "alice")
		for key, value := range headers {
			request.Header.Set(key, value)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if response.StatusCode != http.StatusUnauthorized {
			response.Body.Close()
			t.Fatalf("%s: status %d, want 401", name, response.StatusCode)
		}
		var payload struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		json.NewDecoder(response.Body).Decode(&payload)
		response.Body.Close()
		if payload.Code != "unauthorized" || payload.Message == "" {
			t.Fatalf("%s: unexpected error body: %+v", name, payload)
		}
	}

	// Authorization: Bearer is the only accepted authentication scheme.
	request, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/exec", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer test-key")
	request.Header.Set("X-Runbox-Identity", "alice")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("bearer: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("bearer status %d", response.StatusCode)
	}
}

func TestIdentityHeaders(t *testing.T) {
	ts, _, _, _ := newTestServer(t, nil)
	exec := func(headers map[string]string) int {
		request, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/exec", strings.NewReader(`{"command":"`+echoCommand("hi")+`"}`))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer test-key")
		for key, value := range headers {
			request.Header.Set(key, value)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("request: %v", err)
		}
		response.Body.Close()
		return response.StatusCode
	}
	if status := exec(map[string]string{}); status != http.StatusBadRequest {
		t.Fatalf("missing identity status %d, want 400", status)
	}
	if status := exec(map[string]string{"X-Runbox-Identity": "a b"}); status != http.StatusBadRequest {
		t.Fatalf("invalid identity status %d, want 400", status)
	}
	canonical := map[string]string{"X-Runbox-Identity": "alice"}
	if status := exec(canonical); status != http.StatusOK {
		t.Fatalf("token identity status %d, want 200", status)
	}
	scoped := map[string]string{"X-Runbox-Namespace": "tenant-a", "X-Runbox-Identity": "alice"}
	if status := exec(scoped); status != http.StatusOK {
		t.Fatalf("scoped identity status %d, want 200", status)
	}
	ambiguous := map[string]string{
		"X-Runbox-Identity":  "alice",
		"X-Runbox-Namespace": "tenant-a",
		"X-Runbox-Principal": "alice",
	}
	if status := exec(ambiguous); status != http.StatusBadRequest {
		t.Fatalf("ambiguous identity status %d, want 400", status)
	}
	partial := map[string]string{"X-Runbox-Namespace": "tenant-a"}
	if status := exec(partial); status != http.StatusBadRequest {
		t.Fatalf("partial identity status %d, want 400", status)
	}
	oldHeader := map[string]string{"X-Sandbox-Identity": "alice"}
	if status := exec(oldHeader); status != http.StatusBadRequest {
		t.Fatalf("old identity header status %d, want 400", status)
	}
	foreign := map[string]string{"X-Tenant-Id": "ns", "X-User-Id": "alice"}
	if status := exec(foreign); status != http.StatusBadRequest {
		t.Fatalf("foreign identity headers status %d, want 400", status)
	}
}

func TestAnonymousMode(t *testing.T) {
	ts, _, _, _ := newTestServer(t, func(cfg *config.Config) {
		cfg.Token = ""
		cfg.AllowAnonymous = true
	})
	anonymous, err := sandbox.NewClient(sandbox.ClientOptions{BaseURL: ts.URL, Identity: sandbox.NewIdentity("alice")})
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	result, err := anonymous.Run(context.Background(), sandbox.ExecRequest{Command: echoCommand("anon"), Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("anonymous exec: %v", err)
	}
	if !strings.Contains(result.Stdout, "anon") {
		t.Fatalf("unexpected stdout: %q", result.Stdout)
	}
}

func TestDuplicateIdentityOrCredentialHeaders(t *testing.T) {
	ts, _, _, _ := newTestServer(t, nil)
	for _, tc := range []struct {
		header, value string
		want          int
	}{
		{"X-Runbox-Identity", "alice", 400},
		{"X-Runbox-Namespace", "team", 400},
		{"X-Runbox-Principal", "", 400},
		{"Authorization", "Bearer test-key", 401},
	} {
		req, _ := http.NewRequest("GET", ts.URL+"/v1/path?path=x", nil)
		req.Header.Set("Authorization", "Bearer test-key")
		req.Header.Set("X-Runbox-Identity", "alice")
		req.Header.Set("X-Runbox-Namespace", "team")
		req.Header.Add(tc.header, tc.value)
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != tc.want {
			t.Errorf("%s: got %d, want %d", tc.header, res.StatusCode, tc.want)
		}
	}
}
