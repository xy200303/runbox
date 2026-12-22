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

func TestLegacyUploadRouteRemoved(t *testing.T) {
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
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("status %d, want 404", response.StatusCode)
	}
}

func TestCrossWorkspaceAccess(t *testing.T) {
	_, client, _, _ := newTestServer(t, nil)
	ctx := context.Background()
	uploaded, err := client.Upload(ctx, "secret.txt", strings.NewReader("secret"), 6)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	bob := client.WithIdentity(sandbox.NewIdentity("bob"))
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

func TestDeletePathRemovesFile(t *testing.T) {
	ts, client, _, _ := newTestServer(t, func(cfg *config.Config) {
		cfg.MaxUploadBytes = 4 << 20
		cfg.MaxRequestBytes = 8 << 20
	})
	ctx := context.Background()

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

	if _, err := client.Run(ctx, sandbox.ExecRequest{Command: echoCommand("hi"), Timeout: 5 * time.Second}); err != nil {
		t.Fatal(err)
	}
	response := call(http.MethodDelete, "alice", "big.bin")
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("delete path status %d, want 200", response.StatusCode)
	}

	if _, err := client.Run(ctx, sandbox.ExecRequest{Command: "true", Timeout: 5 * time.Second}); err != nil {
		t.Fatalf("command should run after deleting a file: %v", err)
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
	response = call(http.MethodDelete, "bob", "secret.bin")
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("other identity delete status %d, want 404", response.StatusCode)
	}
}

func TestBatchManifestAndFailureIndex(t *testing.T) {
	_, client, _, _ := newTestServer(t, func(cfg *config.Config) { cfg.MaxUploadBytes = 8 })
	ctx := context.Background()
	send := func(second, data string) error {
		_, err := client.UploadBatch(ctx, []sandbox.FileUpload{
			{Path: "x/a.txt", Reader: strings.NewReader("aaa")},
			{Path: second, Reader: strings.NewReader(data)},
		})
		return err
	}
	if err := send("x/a.txt", "bbb"); err == nil {
		t.Fatal("accepted duplicate path")
	}
	if _, err := client.ReadPath(ctx, sandbox.Identity{}, "x/a.txt"); err == nil {
		t.Fatal("committed an invalid manifest")
	}
	if _, err := client.UploadBytes(ctx, "y/a.txt", []byte("seed")); err != nil {
		t.Fatal(err)
	}
	err := send("y/a.txt", "123456789")
	var partial *sandbox.Error
	if !errors.As(err, &partial) || partial.Status != 413 || partial.FailedIndex == nil || *partial.FailedIndex != 1 || len(partial.Completed) != 1 || partial.Completed[0].Path != "x/a.txt" {
		t.Fatalf("partial result: %#v", err)
	}
	for name, want := range map[string]string{"x/a.txt": "aaa", "y/a.txt": "seed"} {
		b, err := client.ReadPath(ctx, sandbox.Identity{}, name)
		if err != nil || string(b) != want {
			t.Fatalf("read %s: %q %v", name, b, err)
		}
	}
}

func TestPathParameterIsUniqueAndDecodedOnce(t *testing.T) {
	ts, client, _, _ := newTestServer(t, nil)
	for _, value := range []string{"a&path=b", "../x", "a%5Cb", "a%2F.%2Fb", "a%2F%2Fb", "a%2F..%2Fb", "%FF"} {
		req, _ := http.NewRequest("PUT", ts.URL+"/v1/path?path="+value, strings.NewReader("x"))
		req.Header.Set("Authorization", "Bearer test-key")
		req.Header.Set("X-Runbox-Identity", "alice")
		req.Header.Set("Content-Type", "application/octet-stream")
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 400 {
			t.Errorf("%q returned %d", value, res.StatusCode)
		}
	}
	const rel = "folder/%2e%2e/sub/测试 空.txt"
	got, err := client.UploadBytes(context.Background(), rel, []byte{})
	if err != nil || got.Path != rel || got.Size != 0 {
		t.Fatalf("empty file: %+v %v", got, err)
	}
}
