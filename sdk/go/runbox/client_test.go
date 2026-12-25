package runbox

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNewClientValidation(t *testing.T) {
	if _, err := NewClient(ClientOptions{BaseURL: ""}); err == nil {
		t.Fatal("empty base URL must be rejected")
	}
	if _, err := NewClient(ClientOptions{BaseURL: "ftp://example.com"}); err == nil {
		t.Fatal("non-http scheme must be rejected")
	}
	client, err := NewClient(ClientOptions{BaseURL: "http://example.com/"})
	if err != nil || !client.Enabled() {
		t.Fatalf("valid client: %v", err)
	}
}

func TestClientRequiresIdentity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"status":"healthy","version":"test"}`)
	}))
	defer server.Close()
	client, err := NewClient(ClientOptions{BaseURL: server.URL})
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	if _, err := client.Health(context.Background()); err != nil {
		t.Fatalf("health should not require identity: %v", err)
	}
	if _, err := client.Run(context.Background(), ExecRequest{Command: "true"}); err == nil {
		t.Fatal("exec must require identity")
	}
}

func TestClientErrorMapping(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"code":"busy","message":"runner is at capacity"}`)
	}))
	defer server.Close()
	client, err := NewClient(ClientOptions{BaseURL: server.URL, Token: "k", Identity: NewIdentity("alice")})
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	_, err = client.Run(context.Background(), ExecRequest{Command: "true"})
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *Error, got %T", err)
	}
	if apiErr.Status != http.StatusConflict || apiErr.Code != "busy" || apiErr.Message == "" {
		t.Fatalf("unexpected error: %+v", apiErr)
	}
}

func TestClientSendsBearerToken(t *testing.T) {
	var authorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"exit_code":0,"stdout":"","files":[]}`)
	}))
	defer server.Close()
	client, err := NewClient(ClientOptions{BaseURL: server.URL, Token: "secret", Identity: NewIdentity("alice")})
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	if _, err := client.Run(context.Background(), ExecRequest{Command: "true"}); err != nil {
		t.Fatalf("run: %v", err)
	}
	if authorization != "Bearer secret" {
		t.Fatalf("Authorization = %q", authorization)
	}
}

func TestClientDecodesRFC5987Filename(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="____.xlsx"; filename*=UTF-8''%E6%8A%A5%E8%A1%A8.xlsx`)
		_, _ = io.WriteString(w, "data")
	}))
	defer server.Close()
	client, err := NewClient(ClientOptions{BaseURL: server.URL, Identity: NewIdentity("alice")})
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	reader, name, err := client.OpenPath(context.Background(), Identity{}, "out/report.xlsx")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer reader.Close()
	if name != "报表.xlsx" {
		t.Fatalf("filename = %q", name)
	}
}

func TestWithIdentityCopiesClient(t *testing.T) {
	base := &Client{baseURL: "http://example.com", identity: NewIdentity("b")}
	copied := base.WithIdentity(NewIdentity("c"))
	if copied.identity != NewIdentity("c") {
		t.Fatalf("copy identity = %+v", copied.identity)
	}
	if base.identity != NewIdentity("b") {
		t.Fatal("WithIdentity mutated the original client")
	}
	if !strings.HasPrefix(base.baseURL, "http://") {
		t.Fatal("unexpected base URL")
	}
}

func TestOpenPathWithOptionsForwardsRange(t *testing.T) {
	var gotRange string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRange = r.Header.Get("Range")
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="report.pdf"`)
		w.Header().Set("Content-Length", "4")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(w, "part")
	}))
	defer server.Close()

	client, err := NewClient(ClientOptions{BaseURL: server.URL, Token: "k", Identity: NewIdentity("alice")})
	if err != nil {
		t.Fatalf("client: %v", err)
	}

	reader, meta, err := client.OpenPathWithOptions(context.Background(), NewIdentity("alice"), "out/report.pdf", PathOptions{Range: "bytes=0-3"})
	if err != nil {
		t.Fatalf("open range: %v", err)
	}
	defer reader.Close()

	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if string(body) != "part" || gotRange != "bytes=0-3" || meta.Name != "report.pdf" || meta.Size != 4 || meta.ContentType != "application/pdf" {
		t.Fatalf("unexpected range response: body=%q range=%q meta=%+v", body, gotRange, meta)
	}
}

func TestOpenPathKeepsWholeFileMode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Range"); got != "" {
			t.Fatalf("unexpected Range header %q", got)
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="data.csv"`)
		w.Header().Set("Content-Length", "3")
		_, _ = io.WriteString(w, "csv")
	}))
	defer server.Close()

	client, err := NewClient(ClientOptions{BaseURL: server.URL, Identity: NewIdentity("alice")})
	if err != nil {
		t.Fatalf("client: %v", err)
	}

	reader, name, err := client.OpenPath(context.Background(), NewIdentity("alice"), "out/data.csv")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer reader.Close()
	body, _ := io.ReadAll(reader)
	if name != "data.csv" || string(body) != "csv" {
		t.Fatalf("name=%q body=%q", name, body)
	}
}

func TestAdminClientDoesNotRedirectOrSendIdentity(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer admin" || r.Header.Get("X-Runbox-Identity") != "" || r.Header.Get("X-Runbox-Namespace") != "" {
			t.Error("incorrect management headers")
		}
		if r.URL.Path != "/admin/v1/tokens" {
			t.Error("followed credential redirect")
			return
		}
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	transport := srv.Client()
	a, err := NewAdminClient(AdminClientOptions{BaseURL: srv.URL, Token: "admin", HTTPClient: transport})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateToken(t.Context(), TokenGrant{Purpose: "business", Permissions: []string{"files.read"}}); err == nil {
		t.Fatal("redirect succeeded")
	}
	if transport.CheckRedirect != nil {
		t.Fatal("changed caller-owned HTTP client")
	}
	if err := a.RevokeToken(t.Context(), "../../tokens"); err == nil {
		t.Fatal("invalid token ID accepted")
	}
	if calls != 1 {
		t.Fatalf("%d requests for one mutation", calls)
	}
}

func TestIsReadyAndWaitReady(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, `{"status":"ready"}`)
	}))
	defer server.Close()

	client, err := NewClient(ClientOptions{BaseURL: server.URL, Identity: NewIdentity("alice")})
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	if ok, rErr := client.IsReady(context.Background()); rErr != nil || ok {
		t.Fatalf("expected initial 503 not ready, got ok=%v err=%v", ok, rErr)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := client.WaitReady(ctx, 10*time.Millisecond); err != nil {
		t.Fatalf("wait ready: %v", err)
	}
	if calls.Load() < 3 {
		t.Fatalf("expected retries, got %d calls", calls.Load())
	}
}

func TestWaitReadyTimesOut(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client, err := NewClient(ClientOptions{BaseURL: server.URL, Identity: NewIdentity("alice")})
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err = client.WaitReady(ctx, 10*time.Millisecond)
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Code != "not_ready" {
		t.Fatalf("expected not_ready error, got %v", err)
	}
}

func TestMetricsUploadArchiveAndStreamedAttachment(t *testing.T) {
	var received atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/metrics":
			_, _ = io.WriteString(w, "runbox_active_execs 0\n")
		case "/v1/path":
			if r.Method == http.MethodPut {
				_, _ = io.ReadAll(r.Body)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"path":"a.csv","name":"a.csv","size":3}`)
				return
			}
			w.Header().Set("Content-Disposition", `attachment; filename="report.txt"`)
			_, _ = io.WriteString(w, "report-body")
		case "/v1/archive":
			w.Header().Set("Content-Type", "application/x-tar")
			_, _ = io.WriteString(w, "tar-data")
		case "/v1/exec":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("multipart: %v", err)
			}
			file, _, err := r.FormFile("files")
			if err != nil {
				t.Errorf("form file: %v", err)
				return
			}
			defer file.Close()
			data, _ := io.ReadAll(file)
			received.Store(int64(len(data)))
			_, _ = io.WriteString(w, `{"exit_code":0,"stdout":"ok","files":[]}`)
		}
	}))
	defer server.Close()

	client, err := NewClient(ClientOptions{BaseURL: server.URL, Token: "k", Identity: NewIdentity("alice")})
	if err != nil {
		t.Fatal(err)
	}
	if m, mErr := client.Metrics(context.Background()); mErr != nil || m != "runbox_active_execs 0\n" {
		t.Fatalf("metrics: %q %v", m, mErr)
	}
	if up, uErr := client.UploadBytes(context.Background(), "a.csv", []byte("1,2")); uErr != nil || up.Path != "a.csv" {
		t.Fatalf("upload: %+v %v", up, uErr)
	}
	if raw, rErr := client.ReadPath(context.Background(), Identity{}, "out/report.txt"); rErr != nil || string(raw) != "report-body" {
		t.Fatalf("read: %q %v", raw, rErr)
	}
	arch, aErr := client.OpenArchive(context.Background(), Identity{}, []string{"out"})
	if aErr != nil {
		t.Fatal(aErr)
	}
	archBytes, _ := io.ReadAll(arch)
	arch.Close()
	if string(archBytes) != "tar-data" {
		t.Fatalf("archive: %q", archBytes)
	}

	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write(bytes.Repeat([]byte("x"), 1<<16))
		_ = pw.Close()
	}()
	res, err := client.Run(context.Background(), ExecRequest{
		Command: "cat files/input.bin",
		Files:   []FileUpload{{Path: "files/input.bin", Reader: pr}},
	})
	if err != nil || res.ExitCode != 0 || received.Load() != 1<<16 {
		t.Fatalf("streamed attachment: res=%+v received=%d err=%v", res, received.Load(), err)
	}
}
