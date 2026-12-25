package pool

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func shortUnixSocket(t *testing.T, prefix string) string {
	t.Helper()
	var b [4]byte
	_, _ = rand.Read(b[:])
	dir := filepath.Join(os.TempDir(), prefix+hex.EncodeToString(b[:]))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "s.sock")
}

func TestContainerProxyStripsCallerHeadersAndStreamsOverUDS(t *testing.T) {
	sock := shortUnixSocket(t, "rbp")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer internal-jwt" {
				http.Error(w, "bad auth", http.StatusUnauthorized)
				return
			}
			for _, h := range []string{"X-Runbox-Identity", "X-Runbox-Namespace", "X-Runbox-Isolation", "X-Runbox-Stateless"} {
				if r.Header.Get(h) != "" {
					http.Error(w, "leaked header "+h, http.StatusForbidden)
					return
				}
			}
			w.Header().Set("Content-Type", "application/x-ndjson")
			fl, _ := w.(http.Flusher)
			for _, line := range []string{`{"type":"stdout","data":"1"}`, `{"type":"exit","code":0}`} {
				_, _ = w.Write([]byte(line + "\n"))
				if fl != nil {
					fl.Flush()
				}
			}
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	tr := newSocketTransport(sock)
	defer tr.CloseIdleConnections()

	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		newContainerProxy(tr, "internal-jwt", func(rw http.ResponseWriter, _ *http.Request, e error) {
			http.Error(rw, e.Error(), http.StatusBadGateway)
		}).ServeHTTP(w, r)
	}))
	defer gateway.Close()

	req, err := http.NewRequest(http.MethodPost, gateway.URL+"/v1/exec/stream", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Runbox-Identity", "alice")
	req.Header.Set("X-Runbox-Namespace", "acme")
	req.Header.Set("X-Runbox-Isolation", "ephemeral")
	req.Header.Set("X-Runbox-Stateless", "true")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	scanner := bufio.NewScanner(resp.Body)
	var lines []string
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if len(lines) != 2 {
		t.Fatalf("expected 2 streamed NDJSON lines, got %v", lines)
	}
}

func TestDockerClientOverUDS(t *testing.T) {
	sock := shortUnixSocket(t, "rbd")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("/_ping", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("OK"))
	})
	mux.HandleFunc("/info", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Runtimes": map[string]any{
				"runc":         map[string]any{},
				"runbox-runsc": map[string]any{},
			},
		})
	})
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	dc := NewDockerClient(sock)
	if err := dc.Ping(t.Context()); err != nil {
		t.Fatalf("ping failed: %v", err)
	}
	runtimes, err := dc.DetectRuntimes(t.Context())
	if err != nil || !runtimes["runbox-runsc"] {
		t.Fatalf("expected runbox-runsc runtime detection, got (%v, %v)", runtimes, err)
	}
}

func TestPullImageWithMirrorFallbackProgressAndScopeFilter(t *testing.T) {
	if got := RewriteMirrorImage("xy200303/runbox:v0.5.1", "https://docker.1ms.run/"); got != "docker.1ms.run/xy200303/runbox:v0.5.1" {
		t.Fatalf("unexpected mirror rewrite: %q", got)
	}
	if got := RewriteMirrorImage("alpine:latest", "docker.xuanyuan.me"); got != "docker.xuanyuan.me/library/alpine:latest" {
		t.Fatalf("unexpected library mirror rewrite: %q", got)
	}
	if got := RewriteMirrorImage("registry.example.com/team/runbox:v1", "docker.1ms.run"); got != "" {
		t.Fatalf("expected private registry image not to be rewritten, got %q", got)
	}

	var taggedRepo, taggedTag, untagged string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/images/create":
			from := r.URL.Query().Get("fromImage")
			if from == "xy200303/runbox:v0.5.1" {
				// Simulate Docker Hub stalling in mainland China.
				time.Sleep(150 * time.Millisecond)
				return
			}
			if from == "docker.1ms.run/xy200303/runbox:v0.5.1" {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"Pulling from xy200303/runbox","id":"v0.5.1"}` + "\n"))
				_, _ = w.Write([]byte(`{"status":"Downloading","id":"a1b2","progressDetail":{"current":5242880,"total":10485760}}` + "\n"))
				_, _ = w.Write([]byte(`{"status":"Pull complete","id":"a1b2","progressDetail":{"current":10485760,"total":10485760}}` + "\n"))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/tag"):
			taggedRepo = r.URL.Query().Get("repo")
			taggedTag = r.URL.Query().Get("tag")
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/images/"):
			untagged = strings.TrimPrefix(r.URL.Path, "/images/")
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/containers/json":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"Id": "c1", "Labels": map[string]string{"runbox.managed": "true", "runbox.container_id": "ctr_1", "runbox.tier": "shared", "runbox.scope": "/var/lib/runbox-a/workspaces"}},
				{"Id": "c2", "Labels": map[string]string{"runbox.managed": "true", "runbox.container_id": "ctr_2", "runbox.tier": "shared", "runbox.scope": "/var/lib/runbox-b/workspaces"}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	dc := NewDockerClient(srv.URL)
	var updates []PullProgress
	used, err := dc.PullImageWithOptions(t.Context(), "xy200303/runbox:v0.5.1", PullOptions{
		Mirrors:      []string{"docker.1ms.run"},
		StallTimeout: 60 * time.Millisecond,
		OnProgress: func(p PullProgress) {
			updates = append(updates, p)
		},
	})
	if err != nil {
		t.Fatalf("PullImageWithOptions failed: %v", err)
	}
	if used != "docker.1ms.run/xy200303/runbox:v0.5.1" {
		t.Fatalf("expected fallback mirror to succeed, got %q", used)
	}
	if taggedRepo != "xy200303/runbox" || taggedTag != "v0.5.1" || untagged == "" {
		t.Fatalf("expected mirror image re-tagged and untagged, got repo=%q tag=%q untagged=%q", taggedRepo, taggedTag, untagged)
	}
	if len(updates) == 0 || updates[len(updates)-1].DoneLayers != 1 || updates[len(updates)-1].Downloaded != 10485760 {
		t.Fatalf("unexpected progress updates: %+v", updates)
	}

	scoped, err := dc.ListManagedContainers(t.Context(), "/var/lib/runbox-a/workspaces")
	if err != nil || len(scoped) != 1 || scoped[0].DockerID != "c1" {
		t.Fatalf("expected scope-filtered container c1 only, got %+v (err=%v)", scoped, err)
	}
}
