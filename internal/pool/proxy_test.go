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
