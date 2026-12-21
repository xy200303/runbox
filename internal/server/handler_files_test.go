package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/sdk/go"
)

func TestSingleUploadRejectsBatchField(t *testing.T) {
	ts, _, _, _ := newTestServer(t, nil)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("files", "a.txt")
	if err != nil {
		t.Fatalf("part: %v", err)
	}
	_, _ = part.Write([]byte("a"))
	if err := writer.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	request, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/files", &body)
	request.Header.Set("Authorization", "Bearer test-key")
	request.Header.Set("X-Runbox-Identity", "alice")
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", response.StatusCode)
	}
}

func TestCrossWorkspaceAccess(t *testing.T) {
	_, client, _, _ := newTestServer(t, nil)
	ctx := context.Background()
	uploaded, err := client.Upload(ctx, "secret.txt", strings.NewReader("secret"), 6)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	bob := client.WithIdentity(sandbox.TokenIdentity("bob"))
	if _, _, err := bob.OpenPath(ctx, sandbox.Identity{}, uploaded.Path); err == nil {
		t.Fatal("another identity downloaded the file")
	}
}

func TestTraversal(t *testing.T) {
	ts, client, _, _ := newTestServer(t, nil)
	ctx := context.Background()
	if _, err := client.Upload(ctx, "ok.txt", strings.NewReader("ok"), 2); err != nil {
		t.Fatalf("upload: %v", err)
	}
	request, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/path?path="+url.QueryEscape("../etc/passwd"), nil)
	request.Header.Set("Authorization", "Bearer test-key")
	request.Header.Set("X-Runbox-Identity", "alice")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("traversal status %d, want 400", response.StatusCode)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

func TestLargeUploadRangeAndHead(t *testing.T) {
	ts, client, _, _ := newTestServer(t, func(cfg *config.Config) {
		cfg.MaxUploadBytes = 64 << 20
		cfg.MaxRequestBytes = 80 << 20
	})
	const size = int64(33 << 20)

	uploaded, err := client.Upload(context.Background(), "large.bin", io.LimitReader(zeroReader{}, size), size)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if uploaded.Size != size {
		t.Fatalf("uploaded size %d, want %d", uploaded.Size, size)
	}

	request := func(method string, headers map[string]string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, ts.URL+"/v1/path?path="+url.QueryEscape(uploaded.Path), nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("Authorization", "Bearer test-key")
		req.Header.Set("X-Runbox-Identity", "alice")
		for key, value := range headers {
			req.Header.Set(key, value)
		}
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		return response
	}

	response := request(http.MethodGet, map[string]string{"Range": "bytes=0-15"})
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusPartialContent {
		t.Fatalf("range status %d, want 206", response.StatusCode)
	}
	if len(body) != 16 {
		t.Fatalf("range body %d bytes, want 16", len(body))
	}
	if got := response.Header.Get("Content-Range"); got != "bytes 0-15/"+strconv.FormatInt(size, 10) {
		t.Fatalf("content-range %q", got)
	}

	head := request(http.MethodHead, nil)
	head.Body.Close()
	if head.StatusCode != http.StatusOK {
		t.Fatalf("head status %d", head.StatusCode)
	}
	if got := head.Header.Get("Content-Length"); got != strconv.FormatInt(size, 10) {
		t.Fatalf("head content-length %q, want %d", got, size)
	}
}

func TestDeletePathRemovesFileAndFreesQuota(t *testing.T) {
	ts, client, _, _ := newTestServer(t, func(cfg *config.Config) {
		cfg.QuotaBytes = 1 << 20
		cfg.MaxUploadBytes = 4 << 20
		cfg.MaxRequestBytes = 8 << 20
	})
	ctx := context.Background()

	// Uploading is not quota-checked, so this pushes the workspace over the
	// limit without a command ever running.
	if _, err := client.Upload(ctx, "big.bin", strings.NewReader(strings.Repeat("x", 2<<20)), 2<<20); err != nil {
		t.Fatalf("upload: %v", err)
	}

	call := func(method, identity, path string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, ts.URL+"/v1/path?path="+url.QueryEscape(path), nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("Authorization", "Bearer test-key")
		req.Header.Set("X-Runbox-Identity", identity)
		response, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return response
	}

	// Over quota: every command is refused.
	if _, err := client.Run(ctx, sandbox.ExecRequest{Command: "true", Timeout: 5 * time.Second}); err == nil {
		t.Fatal("expected quota_exceeded")
	} else {
		var apiErr *sandbox.Error
		if !errors.As(err, &apiErr) || apiErr.Code != "quota_exceeded" {
			t.Fatalf("code = %v, want quota_exceeded", err)
		}
	}

	// The escape hatch: delete one path without running a command.
	response := call(http.MethodDelete, "alice", "files/big.bin")
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("delete path status %d, want 200", response.StatusCode)
	}

	if _, err := client.Run(ctx, sandbox.ExecRequest{Command: "true", Timeout: 5 * time.Second}); err != nil {
		t.Fatalf("command should run again after freeing space: %v", err)
	}

	// Missing path, workspace root and someone else's path are all rejected.
	for _, testCase := range []struct {
		name     string
		identity string
		path     string
		want     int
	}{
		{"missing", "alice", "files/missing.bin", http.StatusNotFound},
		{"workspace root", "alice", "", http.StatusBadRequest},
		{"dot root", "alice", ".", http.StatusBadRequest},
	} {
		response := call(http.MethodDelete, testCase.identity, testCase.path)
		response.Body.Close()
		if response.StatusCode != testCase.want {
			t.Fatalf("%s: status %d, want %d", testCase.name, response.StatusCode, testCase.want)
		}
	}

	if _, err := client.Upload(ctx, "secret.bin", strings.NewReader("secret"), 6); err != nil {
		t.Fatalf("upload: %v", err)
	}
	response = call(http.MethodDelete, "bob", "files/secret.bin")
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("other identity delete status %d, want 404", response.StatusCode)
	}
}
