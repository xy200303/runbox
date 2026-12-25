package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
