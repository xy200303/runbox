package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestRunboxCLIJoinDoctorPullAndStatus(t *testing.T) {
	// 1. Version
	var out bytes.Buffer
	if err := runCLI([]string{"version"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) == "" {
		t.Fatal("expected non-empty version")
	}

	// 2. Join updates env file cleanly
	envPath := filepath.Join(t.TempDir(), "runboxd.env")
	out.Reset()
	err := runCLI([]string{
		"join", "https://primary.runbox.example:8099",
		"--token", "rbj_testtoken123",
		"--advertise", "https://worker1.runbox.example:8099",
		"--env-file", envPath,
	}, &out, &out)
	if err != nil {
		t.Fatalf("join failed: %v", err)
	}
	parsed := readEnvFile(envPath)
	if parsed["RUNBOX_ROLE"] != "worker" || parsed["RUNBOX_CONTROLLER_URL"] != "https://primary.runbox.example:8099" ||
		parsed["RUNBOX_ADVERTISE_URL"] != "https://worker1.runbox.example:8099" || parsed["RUNBOX_JOIN_TOKEN"] != "rbj_testtoken123" {
		t.Fatalf("unexpected env file contents: %+v", parsed)
	}

	// 3. Doctor and Pull against simulated Docker daemon
	pulled := false
	dockerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/_ping":
			_, _ = w.Write([]byte("OK"))
		case r.URL.Path == "/info":
			_ = json.NewEncoder(w).Encode(map[string]any{"Runtimes": map[string]any{"runc": struct{}{}, "runsc": struct{}{}}})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/images/create"):
			pulled = true
			_, _ = w.Write([]byte(`{"status":"Pull complete"}` + "\n"))
		case strings.HasPrefix(r.URL.Path, "/images/"):
			if !pulled {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"Id": "sha256:123"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer dockerSrv.Close()

	out.Reset()
	if err := runCLI([]string{"pull", "minimal", "--docker-socket", dockerSrv.URL, "--save", "--env-file", envPath}, &out, &out); err != nil {
		t.Fatalf("pull failed: %v", err)
	}
	if !pulled || !strings.HasSuffix(readEnvFile(envPath)["RUNBOX_POOL_IMAGE"], "-minimal") {
		t.Fatalf("expected minimal image pulled and saved, got %+v", readEnvFile(envPath))
	}

	out.Reset()
	if err := runCLI([]string{"doctor", "--docker-socket", dockerSrv.URL, "--env-file", envPath, "--json"}, &out, &out); err != nil {
		t.Fatalf("doctor failed: %v", err)
	}
	var rep doctorReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if !rep.DockerAvailable || !rep.GVisorReady || !rep.ImagePresent {
		t.Fatalf("unexpected doctor report: %+v", rep)
	}
}

func TestRunboxInteractiveSetupModeClusterScheduleAndTokens(t *testing.T) {
	envPath := filepath.Join(t.TempDir(), "runboxd.env")
	var out bytes.Buffer

	// 1. Interactive `runbox setup` -> choose Chinese (1) -> Standalone (1) -> defaults -> toolbox image (2) -> warm=2 -> confirm (Y)
	zhStandaloneInput := strings.Join([]string{
		"1", // Language: 简体中文
		"1", // Mode: standalone
		"",  // Listen: :8099
		"Y", // Enable Admin: yes
		"",  // Admin addr: 127.0.0.1:8100
		"2", // Image: toolbox
		"2", // Warm standby pool: 2
		"Y", // Confirm
	}, "\n") + "\n"
	if err := runCLIWithInput([]string{"setup", "--env-file", envPath, "--no-restart"}, strings.NewReader(zhStandaloneInput), &out, &out); err != nil {
		t.Fatalf("interactive setup (zh standalone) failed: %v\noutput:\n%s", err, out.String())
	}
	env1 := readEnvFile(envPath)
	if env1["RUNBOX_LANG"] != "zh" || env1["RUNBOX_ROLE"] != "standalone" || env1["RUNBOX_WARM_POOL_SIZE"] != "2" ||
		!strings.HasSuffix(env1["RUNBOX_POOL_IMAGE"], "-toolbox") || len(env1["RUNBOX_TOKEN"]) != 64 || len(env1["RUNBOX_ADMIN_TOKEN"]) != 64 {
		t.Fatalf("unexpected standalone env after setup: %+v", env1)
	}
	origBizTok := env1["RUNBOX_TOKEN"]
	origAdmTok := env1["RUNBOX_ADMIN_TOKEN"]

	// 2. `runbox token --raw` and `runbox token --admin --raw`
	out.Reset()
	if err := runCLI([]string{"token", "--raw", "--env-file", envPath}, &out, &out); err != nil || strings.TrimSpace(out.String()) != origBizTok {
		t.Fatalf("token --raw mismatch: got %q err=%v", out.String(), err)
	}
	out.Reset()
	if err := runCLI([]string{"token", "--admin", "--raw", "--env-file", envPath}, &out, &out); err != nil || strings.TrimSpace(out.String()) != origAdmTok {
		t.Fatalf("token --admin --raw mismatch: got %q err=%v", out.String(), err)
	}

	// 3. `runbox cluster init` promotes standalone -> primary while preserving existing tokens!
	out.Reset()
	if err := runCLI([]string{"cluster", "init", "--advertise", "https://box1.example.com:8099", "--env-file", envPath}, &out, &out); err != nil {
		t.Fatalf("cluster init failed: %v", err)
	}
	env2 := readEnvFile(envPath)
	if env2["RUNBOX_ROLE"] != "primary" || env2["RUNBOX_ADVERTISE_URL"] != "https://box1.example.com:8099" ||
		env2["RUNBOX_CONTROLLER_URL"] != "https://box1.example.com:8099" || env2["RUNBOX_TOKEN"] != origBizTok || env2["RUNBOX_ADMIN_TOKEN"] != origAdmTok {
		t.Fatalf("cluster init did not preserve tokens or set URLs properly: %+v", env2)
	}

	// 4. `runbox join-command` and `runbox schedule off|on` against simulated Admin API
	var drained, resumed bool
	adminSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/admin/v1/cluster/join":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"controller_url": "https://box1.example.com:8099",
				"token_id":       "join_1",
				"approval":       "auto",
				"enabled":        true,
				"can_reveal":     true,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/admin/v1/cluster/join/reveal":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token_id":   "join_1",
				"join_token": "rbj_live_secret_999",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/admin/v1/nodes":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"nodes": []map[string]any{{
					"node_id":  "node_primary_abcdef012345",
					"endpoint": "https://box1.example.com:8099",
					"status":   "ready",
					"local":    true,
				}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/admin/v1/nodes/node_primary_abcdef012345/drain":
			drained = true
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/admin/v1/nodes/node_primary_abcdef012345/resume":
			resumed = true
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer adminSrv.Close()

	out.Reset()
	if err := runCLI([]string{"join-command", "--env-file", envPath, "--admin-url", adminSrv.URL}, &out, &out); err != nil {
		t.Fatalf("join-command failed: %v", err)
	}
	if !strings.Contains(out.String(), "rbj_live_secret_999") || !strings.Contains(out.String(), "sudo runbox join https://box1.example.com:8099") {
		t.Fatalf("unexpected join-command output:\n%s", out.String())
	}

	out.Reset()
	if err := runCLI([]string{"schedule", "off", "--env-file", envPath, "--admin-url", adminSrv.URL}, &out, &out); err != nil {
		t.Fatalf("schedule off failed: %v", err)
	}
	if !drained || readEnvFile(envPath)["RUNBOX_SCHEDULABLE"] != "false" {
		t.Fatalf("expected primary local node drained and RUNBOX_SCHEDULABLE=false")
	}
	if err := runCLI([]string{"schedule", "on", "--env-file", envPath, "--admin-url", adminSrv.URL}, &out, &out); err != nil {
		t.Fatalf("schedule on failed: %v", err)
	}
	if !resumed || readEnvFile(envPath)["RUNBOX_SCHEDULABLE"] != "true" {
		t.Fatalf("expected primary local node resumed and RUNBOX_SCHEDULABLE=true")
	}

	// 5. Interactive English `runbox mode` switching to worker
	enWorkerInput := strings.Join([]string{
		"3",                             // Mode: worker
		"https://box1.example.com:8099", // Primary URL
		"rbj_worker_secret",             // Join token
		"https://box2.example.com:8099", // Worker URL
		"Y",                             // Confirm
	}, "\n") + "\n"
	out.Reset()
	if err := runCLIWithInput([]string{"mode", "--lang", "en", "--env-file", envPath, "--no-restart", "--skip-probe"}, strings.NewReader(enWorkerInput), &out, &out); err != nil {
		t.Fatalf("interactive mode (en worker) failed: %v", err)
	}
	env3 := readEnvFile(envPath)
	if env3["RUNBOX_LANG"] != "en" || env3["RUNBOX_ROLE"] != "worker" || env3["RUNBOX_JOIN_TOKEN"] != "rbj_worker_secret" || env3["RUNBOX_TOKEN"] != "" {
		t.Fatalf("unexpected worker env after interactive mode switch: %+v", env3)
	}

	// 6. Switch back to standalone via CLI flag with custom --port and --admin-port
	if err := runCLI([]string{"mode", "standalone", "--port", "18099", "--admin-port", "18100", "--env-file", envPath}, &out, &out); err != nil {
		t.Fatalf("mode standalone failed: %v", err)
	}
	env4 := readEnvFile(envPath)
	if env4["RUNBOX_ROLE"] != "standalone" || len(env4["RUNBOX_TOKEN"]) != 64 || env4["RUNBOX_ADDR"] != ":18099" || env4["RUNBOX_ADMIN_ADDR"] != "127.0.0.1:18100" {
		t.Fatalf("expected standalone role with custom ports and regenerated token, got %+v", env4)
	}
}

func TestPortConflictDetectionAndDockerMirrorMerge(t *testing.T) {
	// Occupy a local TCP port to simulate an existing process blocking Runbox's preferred port.
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	occupiedPort := blocker.Addr().(*net.TCPAddr).Port

	// Wizard should detect that occupiedPort is in use, automatically recommend a free port,
	// and also accept a bare numeric admin port input ("28150" -> "127.0.0.1:28150").
	envPath := filepath.Join(t.TempDir(), "runboxd.env")
	var out bytes.Buffer
	wizardInput := strings.Join([]string{
		"1",     // Mode: standalone
		"",      // Accept auto-shifted free business port
		"Y",     // Enable Admin
		"28150", // Bare numeric admin port
		"3",     // Image: minimal
		"0",     // Warm pool: 0
		"Y",     // Confirm
	}, "\n") + "\n"
	err = runCLIWithInput([]string{
		"setup",
		"--lang", "zh",
		"--port", strconv.Itoa(occupiedPort),
		"--env-file", envPath,
		"--no-restart",
	}, strings.NewReader(wizardInput), &out, &out)
	if err != nil {
		t.Fatalf("setup with occupied port failed: %v\n%s", err, out.String())
	}
	saved := readEnvFile(envPath)
	_, chosenPort, nErr := normalizeListenAddr(saved["RUNBOX_ADDR"], "")
	if nErr != nil || chosenPort == occupiedPort {
		t.Fatalf("expected wizard to shift away from occupied port %d, got RUNBOX_ADDR=%q (output:\n%s)", occupiedPort, saved["RUNBOX_ADDR"], out.String())
	}
	if saved["RUNBOX_ADMIN_ADDR"] != "127.0.0.1:28150" {
		t.Fatalf("expected bare admin port normalized to 127.0.0.1:28150, got %q", saved["RUNBOX_ADMIN_ADDR"])
	}
	if !strings.Contains(saved["RUNBOX_IMAGE_MIRRORS"], "docker.1ms.run") {
		t.Fatalf("expected Chinese setup to configure domestic RUNBOX_IMAGE_MIRRORS fallback, got %+v", saved)
	}

	// Identical --port and --admin-port must be rejected.
	if err := runCLI([]string{"mode", "standalone", "--port", "19099", "--admin-port", "19099", "--env-file", envPath}, &out, &out); err == nil {
		t.Fatal("expected error when --port and --admin-port use the same TCP port")
	}

	// Non-destructive /etc/docker/daemon.json merge must preserve runtimes.runsc and other fields.
	daemonPath := filepath.Join(t.TempDir(), "daemon.json")
	initialJSON := `{"data-root":"/data/docker","runtimes":{"runsc":{"path":"/usr/local/bin/runsc"}},"registry-mirrors":["https://existing.mirror.local"]}`
	if err := os.WriteFile(daemonPath, []byte(initialJSON), 0644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runCLI([]string{"mirror", "--daemon-json", daemonPath, "--env-file", envPath}, &out, &out); err != nil {
		t.Fatalf("runbox mirror failed: %v", err)
	}
	rawAfter, err := os.ReadFile(daemonPath)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(rawAfter, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["data-root"] != "/data/docker" || parsed["runtimes"] == nil {
		t.Fatalf("daemon.json merge lost existing keys: %s", string(rawAfter))
	}
	mirrorsArr, _ := parsed["registry-mirrors"].([]any)
	if len(mirrorsArr) < 4 || mirrorsArr[0] != "https://existing.mirror.local" {
		t.Fatalf("unexpected merged registry-mirrors: %v", mirrorsArr)
	}
}
