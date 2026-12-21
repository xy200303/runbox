package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/sdk/go"
)

func TestAgentTools(t *testing.T) {
	_, client, _, _ := newTestServer(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, path := range []string{"src/a.txt", "src/b.txt"} {
		if err := client.WriteText(ctx, path, "old\n"); err != nil {
			t.Fatal(err)
		}
	}
	if err := client.EditText(ctx, "src/b.txt", []sandbox.Edit{{OldText: "old", NewText: "old B"}}); err != nil {
		t.Fatal(err)
	}
	page, err := client.ReadText(ctx, "src/b.txt", sandbox.TextRange{StartLine: 1})
	if err != nil || page.Content != "old B\n" {
		t.Fatalf("%+v %v", page, err)
	}
	if _, err := exec.LookPath("rg"); err == nil {
		out, err := client.Run(ctx, sandbox.ExecRequest{Command: "rg -n -i -- OLD src/b.txt"})
		if err != nil || out.ExitCode != 0 || !strings.Contains(out.Stdout, "1:old B") {
			t.Fatalf("ripgrep via exec: %+v %v", out, err)
		}
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	diff := "--- a/src/a.txt\n+++ b/src/a.txt\n@@ -1 +1 @@\n-old\n+new\n--- a/src/b.txt\n+++ b/src/b.txt\n@@ -1 +1 @@\n-old B\n+new B\n"
	if result, err := client.ApplyPatch(ctx, sandbox.PatchRequest{Diff: diff, Check: true}); err != nil || result.Applied {
		t.Fatalf("%+v %v", result, err)
	}
	if _, err := client.ApplyPatch(ctx, sandbox.PatchRequest{Diff: strings.Replace(diff, "old B", "missing", 1)}); err == nil {
		t.Fatal("bad patch accepted")
	}
	if result, err := client.ApplyPatch(ctx, sandbox.PatchRequest{Diff: diff}); err != nil || !result.Applied {
		t.Fatalf("%+v %v", result, err)
	}
	for _, name := range []string{"a", "b"} {
		page, err := client.ReadText(ctx, "src/"+name+".txt", sandbox.TextRange{})
		if err != nil || !strings.HasPrefix(page.Content, "new") {
			t.Fatalf("%+v %v", page, err)
		}
	}
	if _, err := client.ApplyPatch(ctx, sandbox.PatchRequest{Diff: "--- /dev/null\n+++ b/../outside\n@@ -0,0 +1 @@\n+outside\n"}); err == nil {
		t.Fatal("unsafe patch accepted")
	}
}

func TestAgentJobs(t *testing.T) {
	_, client, _, _ := newTestServer(t, func(c *config.Config) { c.MaxConcurrency = 1 })
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	j, err := client.StartJob(ctx, sandbox.Command{Command: echoCommand("first") + " && " + sleepCommand()})
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := client.Jobs(ctx)
	if err != nil || len(jobs) != 1 || jobs[0].ID != j.ID {
		t.Fatalf("%v %v", jobs, err)
	}
	output, err := client.JobOutput(ctx, j.ID, 0, 0, 4000)
	if err != nil || !strings.Contains(output.Output, "first") || output.Done {
		t.Fatalf("%v %v", output, err)
	}
	if err := client.WriteText(ctx, "other", "hello"); err != nil {
		t.Fatal(err)
	}
	other := client.WithIdentity(sandbox.TokenIdentity("bob"))
	if _, err := other.JobOutput(ctx, j.ID, 0, 0, 0); err == nil {
		t.Fatal("leaked job logs")
	}
	if _, err := other.StopJob(ctx, j.ID); err == nil {
		t.Fatal("another identity canceled a job")
	}
	if err := client.DeleteWorkspace(ctx, sandbox.Identity{}); err == nil {
		t.Fatal("deleted live workspace")
	}
	if _, err := other.StartJob(ctx, sandbox.Command{Command: "echo no"}); err == nil {
		t.Fatal("slot limit ignored")
	}
	stopped, err := client.StopJob(ctx, j.ID)
	if err != nil || stopped.Status != "canceled" {
		t.Fatalf("%v %v", stopped, err)
	}
	j, err = client.StartJob(ctx, sandbox.Command{Command: echoCommand("next") + " && " + exitCommand(7)})
	if err != nil {
		t.Fatal(err)
	}
	var offset int64
	var out string
	for {
		p, err := client.JobOutput(ctx, j.ID, offset, 4, 2000)
		if err != nil {
			t.Fatal(err)
		}
		out += p.Output
		offset = p.NextOffset
		if p.Done {
			break
		}
	}
	current, err := client.Job(ctx, j.ID)
	if err != nil || current.ExitCode == nil || *current.ExitCode != 7 || !strings.Contains(out, "next") {
		t.Fatalf("%+v %q %v", current, out, err)
	}
	if err := client.DeleteWorkspace(ctx, sandbox.Identity{}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Job(ctx, j.ID); err == nil {
		t.Fatal("retained job after workspace deletion")
	}
}

func TestAgentStream(t *testing.T) {
	_, client, _, _ := newTestServer(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var out, stderr string
	res, err := client.Stream(ctx, sandbox.Command{Command: echoCommand("hello") + " && " + echoCommand("warn") + " 1>&2"}, func(e sandbox.Event) error {
		if e.Type == "stdout" {
			out += e.Data
		} else if e.Type == "stderr" {
			stderr += e.Data
		}
		return nil
	})
	if err != nil || res.ExitCode != 0 || !strings.Contains(out, "hello") || !strings.Contains(stderr, "warn") {
		t.Fatalf("%q %q %+v %v", out, stderr, res, err)
	}
}

func TestAgentMCP(t *testing.T) {
	ts, client, _, _ := newTestServer(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	resp, err := http.Post(ts.URL+"/mcp", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatal(resp.StatusCode)
	}
	session, err := client.ConnectMCP(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 11 {
		t.Fatalf("%+v %v", tools, err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "search_files" {
			t.Fatal("search should go through execute_command")
		}
	}
	for _, call := range []mcp.CallToolParams{
		{Name: "write_file", Arguments: map[string]any{"path": "mcp.txt", "content": "ONE\nTWO\n"}},
		{Name: "read_file", Arguments: map[string]any{"path": "mcp.txt", "start_line": 2}},
	} {
		result, err := session.CallTool(ctx, &call)
		if err != nil || result.IsError {
			t.Fatalf("%s: %+v %v", call.Name, result, err)
		}
		data, _ := json.Marshal(result.StructuredContent)
		if call.Name == "read_file" && (!strings.Contains(string(data), "TWO") || strings.Contains(string(data), "ONE")) {
			t.Fatalf("read: %s", data)
		}
	}
	_, err = client.WithIdentity(sandbox.TokenIdentity("bob")).ReadText(ctx, "mcp.txt", sandbox.TextRange{})
	var api *sandbox.Error
	if !errors.As(err, &api) || api.Status != 404 {
		t.Fatalf("identity isolation: %v", err)
	}
}

func TestAgentTerminal(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux PTY required")
	}
	_, client, _, _ := newTestServer(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	term, err := client.OpenTerminal(ctx, sandbox.Event{Command: "exec /bin/sh -i", Cols: 80, Rows: 20})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	for _, msg := range []sandbox.Event{{Type: "resize", Cols: 92, Rows: 35}, {Type: "input", Data: "stty size; echo $((80+1)); exit 4\n"}} {
		if err := term.Send(ctx, msg); err != nil {
			t.Fatal(err)
		}
	}
	var output string
	for {
		e, err := term.Receive(ctx)
		if err != nil {
			t.Fatal(err)
		}
		output += e.Data
		if e.Type == "exit" {
			if e.Result.ExitCode != 4 || !strings.Contains(output, "35 92") || !strings.Contains(output, "81") {
				t.Fatalf("PTY %q %+v", output, e)
			}
			break
		}
	}
}
