package router_test

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/workspace"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func TestExecUploadAndArchiveRoundTrip(t *testing.T) {
	_, client, _, cfg := newTestServer(t, nil)
	ctx := context.Background()

	result, err := client.Run(ctx, sandbox.ExecRequest{Command: echoCommand("hello"), Timeout: 5 * time.Second})
	if err != nil || result.ExitCode != 0 || !strings.Contains(result.Stdout, "hello") {
		t.Fatalf("unexpected result: %+v %v", result, err)
	}

	uploaded, err := client.Upload(ctx, "note.txt", strings.NewReader("hello-file"), 10)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	result, err = client.Run(ctx, sandbox.ExecRequest{Command: catCommand(uploaded.Path), Timeout: 5 * time.Second})
	if err != nil || !strings.Contains(result.Stdout, "hello-file") {
		t.Fatalf("uploaded input not visible: %+v %v", result, err)
	}

	result, err = client.Run(ctx, sandbox.ExecRequest{
		Command: writeCommand("out/report.txt", "report-data"),
		Timeout: 5 * time.Second,
	})
	if err != nil || len(result.Files) != 1 || result.Files[0].Name != "report.txt" {
		t.Fatalf("unexpected outputs: %+v %v", result, err)
	}

	var archive bytes.Buffer
	if _, err := client.DownloadArchive(ctx, sandbox.Identity{}, []string{"out"}, &archive); err != nil {
		t.Fatalf("archive: %v", err)
	}
	entries := map[string]string{}
	tr := tar.NewReader(&archive)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(tr)
		entries[hdr.Name] = string(data)
	}
	if strings.TrimSpace(entries["out/report.txt"]) != "report-data" {
		t.Fatalf("unexpected archive entries: %+v", entries)
	}

	key, _ := sandbox.NewIdentity("alice").CanonicalKey()
	if err := client.DeleteWorkspace(ctx, sandbox.Identity{}); err != nil {
		t.Fatalf("delete workspace: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.Root, "workspaces", key)); !os.IsNotExist(err) {
		t.Fatal("workspace still exists")
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

func TestLargeUploadRangeHeadAndTraversal(t *testing.T) {
	ts, client, _, _ := newTestServer(t, func(cfg *config.Config) {
		cfg.MaxUploadBytes = 64 << 20
		cfg.MaxRequestBytes = 80 << 20
	})
	const size = int64(33 << 20)

	uploaded, err := client.Upload(context.Background(), "large.bin", io.LimitReader(zeroReader{}, size), size)
	if err != nil || uploaded.Size != size {
		t.Fatalf("upload: %+v %v", uploaded, err)
	}

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/path?path="+url.QueryEscape(uploaded.Path), nil)
	req.Header.Set("Authorization", "Bearer test-key")
	req.Header.Set("X-Runbox-Identity", "alice")
	req.Header.Set("Range", "bytes=0-15")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || len(body) != 16 || resp.Header.Get("Content-Range") != "bytes 0-15/"+strconv.FormatInt(size, 10) {
		t.Fatalf("range: %d len=%d hdr=%q", resp.StatusCode, len(body), resp.Header.Get("Content-Range"))
	}

	travReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/path?path="+url.QueryEscape("../etc/passwd"), nil)
	travReq.Header.Set("Authorization", "Bearer test-key")
	travReq.Header.Set("X-Runbox-Identity", "alice")
	travResp, err := http.DefaultClient.Do(travReq)
	if err != nil {
		t.Fatal(err)
	}
	travResp.Body.Close()
	if travResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("traversal status %d, want 400", travResp.StatusCode)
	}
}

func TestTextAPI(t *testing.T) {
	ts, _, _, _ := newTestServer(t, nil)
	const path = "/v1/text?path=src/main.py"
	call := func(method, targetURL, who, body string) (int, string) {
		req, err := http.NewRequest(method, ts.URL+targetURL, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer test-key")
		req.Header.Set("X-Runbox-Identity", who)
		if method == "PATCH" {
			req.Header.Set("Content-Type", "application/json")
		} else {
			req.Header.Set("Content-Type", "text/plain; charset=utf-8")
		}
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}
	if code, _ := call("PUT", path, "alice", "initial"); code != 201 {
		t.Fatalf("want 201, got %d", code)
	}
	if code, _ := call("PUT", path, "alice", "a\r\n中文\nb\nb\n"); code != 200 {
		t.Fatalf("want 200, got %d", code)
	}
	code, raw := call("GET", path+"&start_line=2&end_line=3&max_lines=1&max_tokens=4", "alice", "")
	if code != 200 {
		t.Fatalf("want 200, got %d", code)
	}
	var page workspace.TextPage
	if err := json.Unmarshal([]byte(raw), &page); err != nil || page.Content != "中文\n" || page.TotalLines != 4 {
		t.Fatalf("unexpected page %+v %v", page, err)
	}
	patch := `{"edits":[{"old_text":"a","new_text":"b"},{"start_line":4,"old_text":"b","new_text":"done"}]}`
	if code, _ := call("PATCH", path, "alice", patch); code != 200 {
		t.Fatalf("patch status %d", code)
	}
	_, got := call("GET", "/v1/path?path=src/main.py", "alice", "")
	if got != "b\r\n中文\nb\ndone\n" {
		t.Fatalf("stored %q", got)
	}
}

func TestAgentToolsJobsStreamAndMCP(t *testing.T) {
	ts, client, _, _ := newTestServer(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Stream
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

	// Jobs
	j, err := client.StartJob(ctx, sandbox.Command{Command: echoCommand("next") + " && " + exitCommand(7)})
	if err != nil {
		t.Fatal(err)
	}
	var offset int64
	var jobOut string
	for {
		p, jErr := client.JobOutput(ctx, j.ID, offset, 4, 2000)
		if jErr != nil {
			t.Fatal(jErr)
		}
		jobOut += p.Output
		offset = p.NextOffset
		if p.Done {
			break
		}
	}
	current, err := client.Job(ctx, j.ID)
	if err != nil || current.ExitCode == nil || *current.ExitCode != 7 || !strings.Contains(jobOut, "next") {
		t.Fatalf("%+v %q %v", current, jobOut, err)
	}

	// MCP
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
	if err != nil || len(tools.Tools) != 16 {
		t.Fatalf("expected 16 MCP tools, got %+v %v", tools, err)
	}

	// Patch if git is available
	if _, err := exec.LookPath("git"); err == nil {
		_ = client.WriteText(ctx, "src/a.txt", "old\n")
		diff := "--- a/src/a.txt\n+++ b/src/a.txt\n@@ -1 +1 @@\n-old\n+new\n"
		if pr, pErr := client.ApplyPatch(ctx, sandbox.PatchRequest{Diff: diff}); pErr != nil || !pr.Applied {
			t.Fatalf("patch failed: %+v %v", pr, pErr)
		}
	}
}
