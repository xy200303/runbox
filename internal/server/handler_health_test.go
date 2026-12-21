package server

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/xy200303/runbox/sdk/go"
)

func TestHealthAndCapabilities(t *testing.T) {
	ts, client, _, _ := newTestServer(t, nil)
	ctx := context.Background()

	health, err := client.Health(ctx)
	if err != nil {
		t.Fatalf("health: %v", err)
	}
	if health.Status != "healthy" || health.Version != "test" {
		t.Fatalf("unexpected health: %+v", health)
	}

	// Health is intentionally reachable without a key for container probes.
	response, err := http.Get(ts.URL + "/health")
	if err != nil {
		t.Fatalf("raw health: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("health status %d", response.StatusCode)
	}

	caps, err := client.Capabilities(ctx)
	if err != nil {
		t.Fatalf("capabilities: %v", err)
	}
	if caps.Version != "test" || caps.Limits.MaxUploadBytes != 1<<20 || !caps.Features["text_api"] {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}
}

func TestReadyAndMetrics(t *testing.T) {
	ts, client, _, _ := newTestServer(t, nil)
	ctx := context.Background()

	ready, err := http.Get(ts.URL + "/ready")
	if err != nil {
		t.Fatalf("ready: %v", err)
	}
	readyBody, _ := io.ReadAll(ready.Body)
	ready.Body.Close()
	if ready.StatusCode != http.StatusOK || !strings.Contains(string(readyBody), `"status":"ready"`) {
		t.Fatalf("unexpected ready response: %d %s", ready.StatusCode, readyBody)
	}

	unauthorized, err := http.Get(ts.URL + "/metrics")
	if err != nil {
		t.Fatalf("metrics without key: %v", err)
	}
	unauthorized.Body.Close()
	if unauthorized.StatusCode != http.StatusUnauthorized {
		t.Fatalf("metrics without key status %d", unauthorized.StatusCode)
	}

	if _, err := client.Run(ctx, sandbox.ExecRequest{Command: echoCommand("metrics"), Timeout: 5 * time.Second}); err != nil {
		t.Fatalf("exec: %v", err)
	}
	uploaded, err := client.Upload(ctx, "metrics.txt", strings.NewReader("hello"), 5)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	reader, _, err := client.OpenPath(ctx, sandbox.Identity{}, uploaded.Path)
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	_, _ = io.ReadAll(reader)
	reader.Close()

	request, _ := http.NewRequest(http.MethodGet, ts.URL+"/metrics", nil)
	request.Header.Set("Authorization", "Bearer test-key")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("metrics: %v", err)
	}
	body, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("metrics status %d", response.StatusCode)
	}
	text := string(body)
	for _, want := range []string{
		`runbox_build_info{version="test"} 1`,
		`runbox_exec_total 1`,
		`runbox_active_execs 0`,
		`runbox_upload_bytes_total 5`,
		`runbox_download_bytes_total 5`,
		`runbox_requests_total{status="4xx"} 1`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("metrics missing %q in:\n%s", want, text)
		}
	}
}
