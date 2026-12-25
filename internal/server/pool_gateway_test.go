package server

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/execauth"
	"github.com/xy200303/runbox/internal/infrastructure/cache"
	"github.com/xy200303/runbox/internal/pool"
	"github.com/xy200303/runbox/internal/runner"
	"github.com/xy200303/runbox/sdk/go"
)

type fakeContainer struct {
	id         string
	tier       string
	cid        string
	runtime    string
	netMode    string
	listener   net.Listener
	httpServer *http.Server
	runner     *runner.Runner
}

type fakeDockerDaemon struct {
	t           *testing.T
	mu          sync.Mutex
	pulled      atomic.Int32
	imageReady  bool
	containers  map[string]*fakeContainer
	createdTier []string
}

func newFakeDockerDaemon(t *testing.T) (*fakeDockerDaemon, *httptest.Server, func()) {
	t.Helper()
	d := &fakeDockerDaemon{
		t:          t,
		containers: make(map[string]*fakeContainer),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/_ping", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	})
	mux.HandleFunc("/info", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Runtimes": map[string]any{
				"runc":  map[string]any{},
				"runsc": map[string]any{},
			},
		})
	})
	mux.HandleFunc("/images/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/images/create") {
			d.pulled.Add(1)
			d.mu.Lock()
			d.imageReady = true
			d.mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":"Pull complete"}` + "\n"))
			return
		}
		d.mu.Lock()
		ready := d.imageReady
		d.mu.Unlock()
		if !ready {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"Id": "sha256:fake"})
	})
	mux.HandleFunc("/containers/json", func(w http.ResponseWriter, _ *http.Request) {
		d.mu.Lock()
		defer d.mu.Unlock()
		var list []map[string]any
		for _, c := range d.containers {
			list = append(list, map[string]any{
				"Id": c.id,
				"Labels": map[string]string{
					"runbox.managed":      "true",
					"runbox.tier":         c.tier,
					"runbox.container_id": c.cid,
				},
			})
		}
		_ = json.NewEncoder(w).Encode(list)
	})
	mux.HandleFunc("/containers/create", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Env        []string          `json:"Env"`
			Labels     map[string]string `json:"Labels"`
			HostConfig struct {
				Binds       []string `json:"Binds"`
				Runtime     string   `json:"Runtime"`
				NetworkMode string   `json:"NetworkMode"`
			} `json:"HostConfig"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		envMap := map[string]string{}
		for _, kv := range body.Env {
			k, v, ok := strings.Cut(kv, "=")
			if ok {
				envMap[k] = v
			}
		}
		var hostWorkspace, hostSockDir string
		for _, b := range body.HostConfig.Binds {
			if strings.HasSuffix(b, ":/workspace:rw") {
				hostWorkspace = strings.TrimSuffix(b, ":/workspace:rw")
			} else if strings.HasSuffix(b, ":/run/runbox-sock:rw") {
				hostSockDir = strings.TrimSuffix(b, ":/run/runbox-sock:rw")
			}
		}
		cid := envMap["RUNBOX_CONTAINER_ID"]
		mode := envMap["RUNBOX_TENANT_MODE"]
		pub := envMap["RUNBOX_EXEC_PUBLIC_KEY"]
		sub := envMap["RUNBOX_EXEC_SUBJECT"]
		oneShot := envMap["RUNBOX_ONE_SHOT"] == "true"

		verifier, err := execauth.NewVerifier(pub, cid, mode)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		rcfg := config.Defaults()
		rcfg.Root = hostWorkspace
		rcfg.AllowMissingCapabilities = true
		sr, err := runner.OpenStateless(rcfg.Runner, runner.StatelessConfig{TenantMode: mode, Subject: sub}, nil)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		sockPath := filepath.Join(hostSockDir, "exec.sock")
		_ = os.Remove(sockPath)
		ln, err := net.Listen("unix", sockPath)
		if err != nil {
			_ = sr.Close()
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		execSrv := NewExecutor(rcfg, sr, ExecutorOptions{
			Verifier:    verifier,
			ContainerID: cid,
			OneShot:     oneShot,
		}, nil)
		httpSrv := &http.Server{Handler: execSrv.Handler()}

		var rnd [6]byte
		_, _ = rand.Read(rnd[:])
		dockerID := "dkr_" + hex.EncodeToString(rnd[:])
		fc := &fakeContainer{
			id:         dockerID,
			tier:       body.Labels["runbox.tier"],
			cid:        cid,
			runtime:    body.HostConfig.Runtime,
			netMode:    body.HostConfig.NetworkMode,
			listener:   ln,
			httpServer: httpSrv,
			runner:     sr,
		}
		d.mu.Lock()
		d.containers[dockerID] = fc
		d.createdTier = append(d.createdTier, fc.tier+":"+fc.runtime+":"+fc.netMode)
		d.mu.Unlock()

		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{"Id": dockerID})
	})
	mux.HandleFunc("/containers/", func(w http.ResponseWriter, r *http.Request) {
		trimmed := strings.TrimPrefix(r.URL.Path, "/containers/")
		if r.Method == http.MethodPost && strings.HasSuffix(trimmed, "/start") {
			id := strings.TrimSuffix(trimmed, "/start")
			d.mu.Lock()
			fc := d.containers[id]
			d.mu.Unlock()
			if fc == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			go func() { _ = fc.httpServer.Serve(fc.listener) }()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodDelete {
			id := trimmed
			d.mu.Lock()
			fc := d.containers[id]
			delete(d.containers, id)
			d.mu.Unlock()
			if fc != nil {
				_ = fc.httpServer.Close()
				_ = fc.listener.Close()
				_ = fc.runner.Close()
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	srv := httptest.NewServer(mux)
	var once sync.Once
	shutdown := func() {
		once.Do(func() {
			srv.Close()
			d.mu.Lock()
			defer d.mu.Unlock()
			for _, fc := range d.containers {
				_ = fc.httpServer.Close()
				_ = fc.listener.Close()
				_ = fc.runner.Close()
			}
			d.containers = map[string]*fakeContainer{}
		})
	}
	t.Cleanup(shutdown)
	return d, srv, shutdown
}

func shortPoolSockRoot(t *testing.T) string {
	t.Helper()
	var b [4]byte
	_, _ = rand.Read(b[:])
	dir := filepath.Join(os.TempDir(), "rbp-"+hex.EncodeToString(b[:]))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestPoolGatewayThreeTiersWakeAndFastFiles(t *testing.T) {
	daemon, dockerSrv, closeDaemon := newFakeDockerDaemon(t)
	cfg := config.Defaults()
	cfg.Root = t.TempDir()
	defer closeDaemon()
	cfg.Token = "host-secret-token"
	cfg.AllowMissingCapabilities = true
	cfg.Pool.Enabled = true
	cfg.Pool.DockerSocket = dockerSrv.URL
	cfg.Pool.SocketRoot = shortPoolSockRoot(t)
	cfg.Pool.Image = "xy200303/runbox:v0.5.0"
	cfg.Pool.AutoPull = true
	cfg.Pool.WarmPoolSize = 1
	cfg.Pool.IdleTTL = 120 * time.Millisecond

	hostRunner, err := runner.Open(cfg.Runner, cfg.Persistence, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer hostRunner.Close()

	tokens, err := auth.Open(hostRunner.State().DB(), auth.Bootstrap{
		BusinessToken: cfg.Token,
		StateDir:      filepath.Join(cfg.Root, "state"),
	})
	if err != nil {
		t.Fatal(err)
	}

	poolMgr, err := pool.Open(pool.Options{
		PoolConfig:    cfg.Pool,
		WorkspacesDir: hostRunner.WorkspacesDir(),
		ReapInterval:  40 * time.Millisecond,
		ReadyTimeout:  5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer poolMgr.Close()

	// Wait for auto-pull + shared warm container + warm standby container.
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		st := poolMgr.Stats()
		if st.ImageReady && st.SharedReady == 1 && st.WarmStandby == 1 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	st := poolMgr.Stats()
	if !st.ImageReady || st.SharedReady != 1 || st.WarmStandby != 1 || daemon.pulled.Load() != 1 {
		t.Fatalf("unexpected initial pool stats: %+v pulled=%d", st, daemon.pulled.Load())
	}

	srv := New(cfg, hostRunner, tokens, cache.Memory(), nil)
	srv.BindPool(poolMgr)
	hostHTTP := httptest.NewServer(srv.Handler())
	defer hostHTTP.Close()
	srv.cfg.AdvertiseURL = hostHTTP.URL

	httpClient := hostHTTP.Client()
	doReq := func(method, path, body, contentType string, extra map[string]string) (*http.Response, string) {
		t.Helper()
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, hostHTTP.URL+path, rdr)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
		req.Header.Set("X-Runbox-Identity", "alice")
		req.Header.Set("X-Runbox-Namespace", "acme")
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		for k, v := range extra {
			req.Header.Set(k, v)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, string(raw)
	}

	// 1. Fast file upload hits host disk directly; shared container reads it over UDS!
	resp, raw := doReq(http.MethodPut, "/v1/path?path=input.txt", "fast-host-upload\n", "application/octet-stream", nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("fast upload status=%d body=%s", resp.StatusCode, raw)
	}
	resp, raw = doReq(http.MethodGet, "/v1/text?path=input.txt", "", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(raw, "fast-host-upload") {
		t.Fatalf("shared UDS read failed: status=%d body=%s", resp.StatusCode, raw)
	}

	// 2. Dedicated tier spawns an isolated container, reaps after idle TTL, and wakes on traffic!
	resp, raw = doReq(http.MethodPut, "/v1/text?path=dedicated.txt", "dedicated-data\n", "text/plain; charset=utf-8", map[string]string{
		"X-Runbox-Isolation": sandbox.IsolationDedicated,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("dedicated write failed: status=%d body=%s", resp.StatusCode, raw)
	}
	if poolMgr.Stats().DedicatedActive != 1 {
		t.Fatalf("expected 1 active dedicated container, got %+v", poolMgr.Stats())
	}

	// Wait for idle reaper to stop dedicated container while keeping files on host disk.
	reapDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(reapDeadline) {
		if poolMgr.Stats().DedicatedActive == 0 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if poolMgr.Stats().DedicatedActive != 0 {
		t.Fatalf("expected dedicated container to be reaped on idle, got %+v", poolMgr.Stats())
	}

	// Fast file download works even while the dedicated container is sleeping!
	resp, raw = doReq(http.MethodGet, "/v1/path?path=dedicated.txt", "", "", nil)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(raw) != "dedicated-data" {
		t.Fatalf("fast download while container sleeping failed: status=%d body=%s", resp.StatusCode, raw)
	}

	// Wake-on-Traffic: requesting text on dedicated tier transparently wakes a new container!
	resp, raw = doReq(http.MethodGet, "/v1/text?path=dedicated.txt", "", "", map[string]string{
		"X-Runbox-Isolation": sandbox.IsolationDedicated,
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(raw, "dedicated-data") {
		t.Fatalf("wake-on-traffic failed: status=%d body=%s", resp.StatusCode, raw)
	}

	// 3. Stateful ephemeral tier runs under runsc + network=none, destroys container immediately, keeps artifact on host for Presign download!
	resp, raw = doReq(http.MethodPut, "/v1/text?path=report.txt", "ephemeral-artifact\n", "text/plain; charset=utf-8", map[string]string{
		"X-Runbox-Isolation": sandbox.IsolationEphemeral,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("stateful ephemeral failed: status=%d body=%s", resp.StatusCode, raw)
	}
	if poolMgr.Stats().EphemeralActive != 0 {
		t.Fatalf("expected ephemeral container destroyed immediately, got %+v", poolMgr.Stats())
	}

	// Presign download from host after ephemeral container was destroyed!
	presignBody, _ := json.Marshal(map[string]any{
		"method":    "GET",
		"path":      "report.txt",
		"max_bytes": 1024,
		"presign":   true,
	})
	resp, raw = doReq(http.MethodPost, "/v1/transfers", string(presignBody), "application/json", nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("presign failed: status=%d body=%s", resp.StatusCode, raw)
	}
	var tr sandbox.Transfer
	if err := json.Unmarshal([]byte(raw), &tr); err != nil {
		t.Fatal(err)
	}
	browserResp, err := httpClient.Get(tr.URL)
	if err != nil {
		t.Fatal(err)
	}
	browserBytes, _ := io.ReadAll(browserResp.Body)
	browserResp.Body.Close()
	if browserResp.StatusCode != http.StatusOK || strings.TrimSpace(string(browserBytes)) != "ephemeral-artifact" {
		t.Fatalf("browser presigned download failed: status=%d body=%q", browserResp.StatusCode, string(browserBytes))
	}

	// 4. Stateless ephemeral tier consumes pre-warmed container and replenishes warm pool!
	resp, raw = doReq(http.MethodPut, "/v1/text?path=scratch.txt", "stateless-ok\n", "text/plain; charset=utf-8", map[string]string{
		"X-Runbox-Isolation": sandbox.IsolationEphemeral,
		"X-Runbox-Stateless": "true",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("stateless ephemeral failed: status=%d body=%s", resp.StatusCode, raw)
	}
	// Stateless write must NOT pollute alice's persistent workspace.
	resp, _ = doReq(http.MethodGet, "/v1/path?path=scratch.txt", "", "", nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected stateless file not to exist in persistent workspace, got %d", resp.StatusCode)
	}

	// Verify runsc + network=none were requested for ephemeral containers.
	daemon.mu.Lock()
	tiers := append([]string(nil), daemon.createdTier...)
	daemon.mu.Unlock()
	foundRunsc := false
	for _, entry := range tiers {
		if entry == "ephemeral:runsc:none" {
			foundRunsc = true
			break
		}
	}
	if !foundRunsc {
		t.Fatalf("expected ephemeral:runsc:none container creation, got %v", tiers)
	}
	_ = bytes.MinRead
}
