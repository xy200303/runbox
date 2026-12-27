package router_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/cache"
	"github.com/xy200303/runbox/internal/daemon/infrastructure/database"
	authmodel "github.com/xy200303/runbox/internal/daemon/module/auth/model"
	authservice "github.com/xy200303/runbox/internal/daemon/module/auth/service"
	transferservice "github.com/xy200303/runbox/internal/daemon/module/transfer/service"
	"github.com/xy200303/runbox/internal/daemon/router"
	"github.com/xy200303/runbox/internal/shared/config"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func TestAdminUIDisabledAndLoginLimit(t *testing.T) {
	cfg := config.Defaults()
	cfg.AdminEnabled = true
	cfg.AdminUIEnabled = false
	cfg.Token = "admin-test-token"
	dbStore, err := database.Open(filepath.Join(t.TempDir(), "admin.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dbStore.Close()
	authStore, err := authmodel.New(dbStore)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := authservice.Open(authStore, authservice.Bootstrap{MasterToken: cfg.Token})
	if err != nil {
		t.Fatal(err)
	}
	c := cache.Memory()
	defer c.Close()

	app := router.New(router.Dependencies{Config: cfg, Tokens: tokens, Cache: c})
	request := func(h http.Handler) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8099/admin/v1/session", nil)
		req.Header.Set("Origin", "http://127.0.0.1:8099")
		out := httptest.NewRecorder()
		h.ServeHTTP(out, req)
		return out
	}
	if status := request(app.Handler()).Code; status != 404 {
		t.Fatal(status)
	}
	cfg.AdminUIEnabled = true
	app = router.New(router.Dependencies{Config: cfg, Tokens: tokens, Cache: c})
	h := app.Handler()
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

func TestSinglePortAndOptionalSplitAdminListener(t *testing.T) {
	c := cache.Memory()
	defer c.Close()
	get := func(h http.Handler, path string) int {
		out := httptest.NewRecorder()
		h.ServeHTTP(out, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8099"+path, nil))
		return out.Code
	}

	singleCfg := config.Defaults()
	singleServer := router.New(router.Dependencies{Config: singleCfg, Cache: c})
	if got := get(singleServer.Handler(), "/admin"); got != http.StatusFound {
		t.Fatalf("expected /admin redirect 302, got %d", got)
	}
	if got := get(singleServer.Handler(), "/admin/"); got != 200 && got != 503 {
		t.Fatalf("expected /admin/ UI served on :8099, got %d", got)
	}
	if got := get(singleServer.Handler(), "/"); got != 404 {
		t.Fatalf("expected root / on :8099 to stay 404, got %d", got)
	}

	splitCfg := config.Defaults()
	splitCfg.AdminAddr = "127.0.0.1:8100"
	splitServer := router.New(router.Dependencies{Config: splitCfg, Cache: c})
	for _, path := range []string{"/admin/", "/admin/v1/session"} {
		if status := get(splitServer.Handler(), path); status != 404 {
			t.Errorf("split main handler exposed %s with status %d", path, status)
		}
	}
	if got := get(splitServer.AdminHandler(), "/"); got != 200 && got != 503 {
		t.Fatalf("expected / served on dedicated AdminHandler, got %d", got)
	}
}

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
		_ = json.NewDecoder(response.Body).Decode(&payload)
		response.Body.Close()
		if payload.Code != "unauthorized" || payload.Message == "" {
			t.Fatalf("%s: unexpected error body: %+v", name, payload)
		}
	}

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

func TestIdentityHeadersAndAnonymousMode(t *testing.T) {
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
	if status := exec(map[string]string{"X-Runbox-Identity": "alice"}); status != http.StatusOK {
		t.Fatalf("token identity status %d, want 200", status)
	}
	if status := exec(map[string]string{"X-Runbox-Namespace": "tenant-a", "X-Runbox-Identity": "alice"}); status != http.StatusOK {
		t.Fatalf("scoped identity status %d, want 200", status)
	}
	if status := exec(map[string]string{"X-Runbox-Identity": "alice", "X-Runbox-Namespace": "tenant-a", "X-Runbox-Principal": "alice"}); status != http.StatusBadRequest {
		t.Fatalf("ambiguous identity status %d, want 400", status)
	}

	anonTS, _, _, _ := newTestServer(t, func(cfg *config.Config) {
		cfg.Token = ""
		cfg.AllowAnonymous = true
	})
	anonymous, err := sandbox.NewClient(sandbox.ClientOptions{BaseURL: anonTS.URL, Identity: sandbox.NewIdentity("alice")})
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	result, err := anonymous.Run(context.Background(), sandbox.ExecRequest{Command: echoCommand("anon"), Timeout: 5 * time.Second})
	if err != nil || !strings.Contains(result.Stdout, "anon") {
		t.Fatalf("anonymous exec: %+v %v", result, err)
	}
}

func TestHealthReadyCapabilitiesAndMetrics(t *testing.T) {
	ts, client, _, _ := newTestServer(t, nil)
	ctx := context.Background()

	health, err := client.Health(ctx)
	if err != nil || health.Status != "healthy" || health.Version != "test" {
		t.Fatalf("unexpected health: %+v %v", health, err)
	}
	caps, err := client.Capabilities(ctx)
	if err != nil || caps.Version != "test" || caps.Limits.MaxUploadBytes != 1<<20 || !caps.Features["text_api"] {
		t.Fatalf("unexpected capabilities: %+v %v", caps, err)
	}
	ready, err := http.Get(ts.URL + "/ready")
	if err != nil {
		t.Fatal(err)
	}
	readyBody, _ := io.ReadAll(ready.Body)
	ready.Body.Close()
	if ready.StatusCode != http.StatusOK || !strings.Contains(string(readyBody), `"status":"ready"`) {
		t.Fatalf("unexpected ready: %d %s", ready.StatusCode, readyBody)
	}

	if _, err := client.Run(ctx, sandbox.ExecRequest{Command: echoCommand("metrics"), Timeout: 5 * time.Second}); err != nil {
		t.Fatal(err)
	}
	uploaded, err := client.Upload(ctx, "metrics.txt", strings.NewReader("hello"), 5)
	if err != nil {
		t.Fatal(err)
	}
	reader, _, err := client.OpenPath(ctx, sandbox.Identity{}, uploaded.Path)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(reader)
	reader.Close()

	request, _ := http.NewRequest(http.MethodGet, ts.URL+"/metrics", nil)
	request.Header.Set("Authorization", "Bearer test-key")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	text := string(body)
	for _, want := range []string{
		`runbox_build_info{version="test"} 1`,
		`runbox_exec_total 1`,
		`runbox_active_execs 0`,
		`runbox_upload_bytes_total 5`,
		`runbox_download_bytes_total 5`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("metrics missing %q in:\n%s", want, text)
		}
	}
}

func TestHTTPFileRelay(t *testing.T) {
	_, client, _, cfg := newTestServer(t, nil)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			if _, _, err := client.DownloadPathTo(r.Context(), sandbox.Identity{}, "files/stream.bin", w); err != nil {
				t.Error(err)
			}
			return
		}
		if _, err := client.Upload(r.Context(), "files/stream.bin", r.Body, r.ContentLength); err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		w.WriteHeader(201)
	}))
	defer gateway.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	reader, writer := io.Pipe()
	defer writer.Close()
	req, err := http.NewRequestWithContext(ctx, "POST", gateway.URL, reader)
	if err != nil {
		t.Fatal(err)
	}
	type response struct {
		res *http.Response
		err error
	}
	done := make(chan response, 1)
	go func() { res, err := gateway.Client().Do(req); done <- response{res, err} }()
	prefix := bytes.Repeat([]byte("12345678"), 32768)
	if _, err := writer.Write(prefix); err != nil {
		t.Fatal(err)
	}
	for {
		matches, err := filepath.Glob(filepath.Join(cfg.Root, "workspaces", "*", "files", ".upload-*"))
		if err != nil {
			t.Fatal(err)
		}
		if len(matches) > 0 {
			info, err := os.Stat(matches[0])
			if err == nil && info.Size() > 0 {
				break
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("downstream received no bytes before EOF")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if _, err := io.WriteString(writer, "last"); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	result := <-done
	if result.err != nil {
		t.Fatal(result.err)
	}
	result.res.Body.Close()
	if result.res.StatusCode != 201 {
		t.Fatal(result.res.StatusCode)
	}
	resp, err := gateway.Client().Get(gateway.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err != nil || !bytes.Equal(got, append(prefix, "last"...)) {
		t.Fatalf("round trip: %d bytes, %v", len(got), err)
	}
}

func TestPresignedTransfer(t *testing.T) {
	_, client, _, cfg := newTestServer(t, nil)
	const origin = "https://app.example"
	const path = "docs/测试 +&%.txt"
	sign := func(method string, limit int64) string {
		t.Helper()
		link, err := client.Presign(t.Context(), sandbox.TransferRequest{Method: method, Path: path, MaxBytes: limit, Origin: origin})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(link, cfg.Token) || strings.Contains(link, "alice") || strings.Contains(link, transferservice.TransferPrefix) {
			t.Fatal("unexpected credentials in URL")
		}
		return link
	}
	send := func(method, link, source, body string, status int, headers ...string) string {
		t.Helper()
		req, err := http.NewRequest(method, link, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", source)
		if method == "PUT" {
			req.Header.Set("Content-Type", "application/octet-stream")
		}
		for i := 0; i < len(headers); i += 2 {
			req.Header.Add(headers[i], headers[i+1])
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status {
			t.Fatalf("%s: got %d, want %d: %s %v", method, res.StatusCode, status, b, err)
		}
		if status < 300 && res.Header.Get("Access-Control-Allow-Origin") != origin {
			t.Fatal("missing browser origin")
		}
		return string(b)
	}
	put := sign("PUT", 5)
	send("OPTIONS", put, origin, "", 204, "Access-Control-Request-Method", "PUT")
	send("PUT", put, origin, "hello", 201)
	send("PUT", put, origin, "hello", 401)
	link := sign("GET", 5)
	send("GET", link, origin, "", 400, "Authorization", "Bearer "+cfg.Token)
	send("GET", link+"&path=a", origin, "", 400)
	send("GET", link, "https://other.example", "", 403)
	send("PUT", link, origin, "hello", 403)
	for _, field := range []string{"path", "expires", "signature", "id"} {
		u, _ := url.Parse(link)
		q := u.Query()
		q.Set(field, q.Get(field)+"00")
		u.RawQuery = q.Encode()
		send("GET", u.String(), origin, "", 403)
	}
	if send("GET", link, origin, "", 200) != "hello" {
		t.Fatal("content mismatch")
	}
	send("GET", link, origin, "", 401)
	send("PUT", sign("PUT", 2), origin, "long", 413)
	send("GET", sign("GET", 2), origin, "", 413)
}

func TestAdminTransferDoesNotRecreateRemovedWorkspace(t *testing.T) {
	ts, biz, _, cfg := newTestServer(t, func(c *config.Config) { c.AdminEnabled = true })
	ctx := t.Context()
	admin, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{BaseURL: ts.URL, Token: cfg.Token})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := biz.UploadBytes(ctx, "old.txt", []byte("test")); err != nil {
		t.Fatal(err)
	}
	key, _ := sandbox.NewIdentity("alice").CanonicalKey()
	target, err := admin.PresignWorkspaceFile(ctx, key, sandbox.WorkspaceTransferRequest{Method: "PUT", Path: "new.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if err := biz.DeleteWorkspace(ctx, sandbox.Identity{}); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, "PUT", target, strings.NewReader("new"))
	if err != nil {
		t.Fatal("invalid upload URL")
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal("upload transport error")
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("upload into removed workspace returned %d", res.StatusCode)
	}
	if _, err := admin.BrowseWorkspace(ctx, key, sandbox.DirectoryQuery{}); err == nil {
		t.Fatal("workspace was recreated")
	}
}
