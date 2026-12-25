//go:build integration

package integration_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func TestClusterSDK(t *testing.T) {
	if os.Getenv("RUNBOX_TEST_CA") == "" {
		t.Skip("requires test_cluster.py")
	}
	roots := x509.NewCertPool()
	pem, err := os.ReadFile(os.Getenv("RUNBOX_TEST_CA"))
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		t.Fatal("missing test CA")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{RootCAs: roots}
	defer tr.CloseIdleConnections()
	hc := &http.Client{Transport: tr, Timeout: 20 * time.Second}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	admin, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{BaseURL: os.Getenv("RUNBOX_ADMIN_URL"), Token: os.Getenv("RUNBOX_ADMIN_TOKEN"), HTTPClient: hc})
	if err != nil {
		t.Fatal(err)
	}
	if nodes, err := admin.ListNodes(ctx); err != nil || len(nodes) < 2 {
		t.Fatal("node listing", err)
	}
	if cfg, err := admin.GetJoin(ctx); err != nil || !cfg.Enabled {
		t.Fatal("join policy", err)
	}
	client, err := sandbox.NewClient(sandbox.ClientOptions{BaseURL: os.Getenv("RUNBOX_URL"), Token: os.Getenv("RUNBOX_TOKEN"), Cluster: true, HTTPClient: hc})
	if err != nil {
		t.Fatal(err)
	}
	data := client.WithIdentity(sandbox.ScopedIdentity("acme", "alice"))
	errors := make(chan error, 12)
	for i := range 12 {
		go func() {
			_, err := data.Upload(ctx, "go/"+string(rune('a'+i)), strings.NewReader("go"), 2)
			errors <- err
		}()
	}
	for range 12 {
		if err := <-errors; err != nil {
			t.Fatal(err)
		}
	}
	if route, err := data.Resolve(ctx); err != nil || route.Endpoint != os.Getenv("WORKER_URL") {
		t.Fatal("route", err)
	}
	result, err := data.Run(ctx, sandbox.ExecRequest{Command: "cat go/a"})
	if err != nil || result.Stdout != "go" {
		t.Fatal("command", err)
	}
	term, err := data.OpenTerminal(ctx, sandbox.Event{Command: "exit 7", Cols: 80, Rows: 20})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	for {
		event, err := term.Receive(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if event.Type == "exit" {
			if event.Result == nil || event.Result.ExitCode != 7 {
				t.Fatal("terminal status")
			}
			break
		}
	}
	session, err := data.ConnectMCP(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	response, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "read_file", Arguments: map[string]any{"path": "go/a"}})
	if err != nil || response.IsError {
		t.Fatal("MCP read failed", err)
	}

	job, err := data.StartJob(ctx, sandbox.Command{Command: "sleep 30"})
	if err != nil {
		t.Fatal(err)
	}
	namespace := "acme"
	tasks, err := admin.ListTasks(ctx, &namespace)
	if err != nil {
		t.Fatal(err)
	}
	var ref string
	for _, task := range tasks {
		if task.JobID == job.ID && task.NodeID != "" {
			ref = task.ID
		}
	}
	if ref == "" {
		t.Fatal("job has no management reference")
	}
	if result, err := admin.StopTask(ctx, ref); err != nil || result.Status != "canceled" {
		t.Fatal("stop", err)
	}
	if totals, err := admin.Overview(ctx, &namespace); err != nil || totals.Partial || totals.RunningJobs != 0 {
		t.Fatal("overview", err)
	}

	key, err := sandbox.ScopedIdentity("acme", "alice").CanonicalKey()
	if err != nil {
		t.Fatal(err)
	}
	seven := int64(7)
	target := sandbox.PolicyTarget{Namespace: "acme"}
	if _, err := admin.UpdatePolicy(ctx, target, sandbox.PolicyPatch{"max_upload_bytes": &seven}); err != nil {
		t.Fatal(err)
	}
	if result, err := admin.GetPolicy(ctx, sandbox.PolicyTarget{IdentityHash: key}); err != nil || result.Effective["max_upload_bytes"] != seven {
		t.Fatal("inherit", err)
	}
	if _, err := admin.UpdatePolicy(ctx, target, sandbox.PolicyPatch{"max_upload_bytes": nil}); err != nil {
		t.Fatal(err)
	}
}
