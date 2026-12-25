package service

import (
	"bufio"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"github.com/xy200303/runbox/internal/shared/docker"
	"io"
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
			if r.Header.Get("Authorization") != "" {
				http.Error(w, "leaked Authorization header", http.StatusForbidden)
				return
			}
			for _, h := range []string{"X-Runbox-Identity", "X-Runbox-Namespace", "X-Runbox-Isolation", "X-Runbox-Stateless"} {
				if r.Header.Get(h) != "" {
					http.Error(w, "leaked header "+h, http.StatusForbidden)
					return
				}
			}
			if r.Header.Get("X-Runbox-Exec-Subject") != "sub_alice" || r.Header.Get("X-Runbox-Exec-Namespace") != "acme" || r.Header.Get("X-Runbox-Exec-UID") != "20001" {
				http.Error(w, "missing exec headers", http.StatusUnauthorized)
				return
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
		newContainerProxy(tr, execIdentity{
			Subject:     "sub_alice",
			Namespace:   "acme",
			UID:         20001,
			Permissions: []string{"read", "write", "execute"},
		}, func(rw http.ResponseWriter, _ *http.Request, e error) {
			http.Error(rw, e.Error(), http.StatusBadGateway)
		}).ServeHTTP(w, r)
	}))
	defer gateway.Close()

	req, err := http.NewRequest(http.MethodPost, gateway.URL+"/v1/exec/stream", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer external-master-token")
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

func writeStdcopyFrame(w io.Writer, streamType byte, payload []byte) error {
	var hdr [8]byte
	hdr[0] = streamType
	binary.BigEndian.PutUint32(hdr[4:8], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

func TestDialContainerSocketHijackedVsockStream(t *testing.T) {
	// Start a real unix-socket HTTP server representing runbox-exec inside a container.
	execSock := shortUnixSocket(t, "rbvsock")
	execLn, err := net.Listen("unix", execSock)
	if err != nil {
		t.Fatal(err)
	}
	defer execLn.Close()

	execSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/x-ndjson")
			fl, _ := w.(http.Flusher)
			for _, line := range []string{`{"type":"stdout","data":"vsock-ok"}`, `{"type":"exit","code":0}`} {
				_, _ = w.Write([]byte(line + "\n"))
				if fl != nil {
					fl.Flush()
				}
			}
		}),
	}
	go func() { _ = execSrv.Serve(execLn) }()
	defer execSrv.Close()

	// Fake Docker Engine supporting POST /containers/{id}/exec and hijacked POST /exec/{id}/start (Tty:false stdcopy).
	dockerMux := http.NewServeMux()
	dockerMux.HandleFunc("/containers/dkr_1/exec", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{"Id": "exec_123"})
	})
	dockerMux.HandleFunc("/exec/exec_123/start", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		hj, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "hijack unsupported", http.StatusInternalServerError)
			return
		}
		conn, brw, err := hj.Hijack()
		if err != nil {
			return
		}
		defer conn.Close()

		_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nContent-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
		_ = brw.Flush()

		targetConn, err := net.Dial("unix", execSock)
		if err != nil {
			return
		}
		defer targetConn.Close()

		// Inject an out-of-band stderr stdcopy frame to verify dockerStdcopyConn strips streamType=2 cleanly!
		_ = writeStdcopyFrame(conn, 2, []byte("harmless stderr log\n"))

		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = io.Copy(targetConn, brw)
			if uc, ok := targetConn.(*net.UnixConn); ok {
				_ = uc.CloseWrite()
			}
		}()

		buf := make([]byte, 4096)
		for {
			n, rErr := targetConn.Read(buf)
			if n > 0 {
				if wErr := writeStdcopyFrame(conn, 1, buf[:n]); wErr != nil {
					break
				}
			}
			if rErr != nil {
				break
			}
		}
		<-done
	})
	dockerSrv := httptest.NewServer(dockerMux)
	defer dockerSrv.Close()

	dc := docker.NewDockerClient(dockerSrv.URL)
	tr := newDockerExecTransport(dc, "dkr_1", execSock)
	defer tr.CloseIdleConnections()

	client := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	// Make TWO requests over the same transport to verify HTTP/1.1 Keep-Alive connection reuse!
	for i := range 2 {
		resp, err := client.Get("http://unix/v1/exec/stream")
		if err != nil {
			t.Fatalf("call %d failed: %v", i, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), "vsock-ok") {
			t.Fatalf("call %d unexpected response: status=%d body=%q", i, resp.StatusCode, string(raw))
		}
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

	dc := docker.NewDockerClient(sock)
	if err := dc.Ping(t.Context()); err != nil {
		t.Fatalf("ping failed: %v", err)
	}
	runtimes, err := dc.DetectRuntimes(t.Context())
	if err != nil || !runtimes["runbox-runsc"] {
		t.Fatalf("expected runbox-runsc runtime detection, got (%v, %v)", runtimes, err)
	}
}

func TestPullImageWithMirrorFallbackProgressAndScopeFilter(t *testing.T) {
	if got := docker.RewriteMirrorImage("xy200303/runbox:v0.6.0", "https://docker.1ms.run/"); got != "docker.1ms.run/xy200303/runbox:v0.6.0" {
		t.Fatalf("unexpected mirror rewrite: %q", got)
	}
	if got := docker.RewriteMirrorImage("alpine:latest", "docker.xuanyuan.me"); got != "docker.xuanyuan.me/library/alpine:latest" {
		t.Fatalf("unexpected library mirror rewrite: %q", got)
	}
	if got := docker.RewriteMirrorImage("registry.example.com/team/runbox:v1", "docker.1ms.run"); got != "" {
		t.Fatalf("expected private registry image not to be rewritten, got %q", got)
	}

	var taggedRepo, taggedTag, untagged string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/images/create":
			from := r.URL.Query().Get("fromImage")
			if from == "xy200303/runbox:v0.6.0" {
				time.Sleep(150 * time.Millisecond)
				return
			}
			if from == "docker.1ms.run/xy200303/runbox:v0.6.0" {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"Pulling from xy200303/runbox","id":"v0.6.0"}` + "\n"))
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

	dc := docker.NewDockerClient(srv.URL)
	var updates []docker.PullProgress
	used, err := dc.PullImageWithOptions(t.Context(), "xy200303/runbox:v0.6.0", docker.PullOptions{
		Mirrors:      []string{"docker.1ms.run"},
		StallTimeout: 60 * time.Millisecond,
		OnProgress: func(p docker.PullProgress) {
			updates = append(updates, p)
		},
	})
	if err != nil {
		t.Fatalf("PullImageWithOptions failed: %v", err)
	}
	if used != "docker.1ms.run/xy200303/runbox:v0.6.0" {
		t.Fatalf("expected fallback mirror to succeed, got %q", used)
	}
	if taggedRepo != "xy200303/runbox" || taggedTag != "v0.6.0" || untagged == "" {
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
