package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/sdk/go"
)

func TestExecRoundTrip(t *testing.T) {
	_, client, _, _ := newTestServer(t, nil)
	ctx := context.Background()

	result, err := client.Run(ctx, sandbox.ExecRequest{Command: echoCommand("hello"), Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if result.ExitCode != 0 || !strings.Contains(result.Stdout, "hello") {
		t.Fatalf("unexpected result: %+v", result)
	}

	result, err = client.Run(ctx, sandbox.ExecRequest{Command: exitCommand(3), Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("exit exec: %v", err)
	}
	if result.ExitCode != 3 {
		t.Fatalf("exit code %d, want 3", result.ExitCode)
	}

	_, err = client.Run(ctx, sandbox.ExecRequest{Command: sleepCommand(), Timeout: 200 * time.Millisecond})
	var apiErr *sandbox.Error
	if !errors.As(err, &apiErr) || apiErr.Code != "timeout" {
		t.Fatalf("expected timeout error, got %v", err)
	}
}

func TestUploadExec(t *testing.T) {
	_, client, _, cfg := newTestServer(t, nil)
	ctx := context.Background()

	uploaded, err := client.Upload(ctx, "note.txt", strings.NewReader("hello-file"), 10)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	result, err := client.Run(ctx, sandbox.ExecRequest{
		Command: catCommand(uploaded.Path),
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("exec input: %v", err)
	}
	if !strings.Contains(result.Stdout, "hello-file") {
		t.Fatalf("uploaded input not visible: %q", result.Stdout)
	}

	// Attachments can also be streamed with the exec request itself.
	result, err = client.Run(ctx, sandbox.ExecRequest{
		Command: catCommand("files/inline.txt"),
		Files:   []sandbox.FileUpload{{Path: "files/inline.txt", Reader: strings.NewReader("inline-data")}},
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("exec with file: %v", err)
	}
	if !strings.Contains(result.Stdout, "inline-data") {
		t.Fatalf("inline attachment not visible: %q", result.Stdout)
	}

	result, err = client.Run(ctx, sandbox.ExecRequest{
		Command: writeCommand("out/report.txt", "report-data"),
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("exec output: %v", err)
	}
	if len(result.Files) != 1 || result.Files[0].Name != "report.txt" {
		t.Fatalf("unexpected outputs: %+v", result.Files)
	}
	outputPath := result.Files[0].Path

	reader, name, err := client.OpenPath(ctx, sandbox.Identity{}, outputPath)
	if err != nil {
		t.Fatalf("download output: %v", err)
	}
	if name != "report.txt" {
		t.Fatalf("download name %q", name)
	}
	content, _ := io.ReadAll(reader)
	reader.Close()
	if !strings.Contains(string(content), "report-data") {
		t.Fatalf("output content %q", content)
	}

	reader, _, err = client.OpenPath(ctx, sandbox.Identity{}, "out/report.txt")
	if err != nil {
		t.Fatalf("open path: %v", err)
	}
	pathContent, _ := io.ReadAll(reader)
	reader.Close()
	if !strings.Contains(string(pathContent), "report-data") {
		t.Fatalf("path content %q", pathContent)
	}

	entries, err := client.List(ctx, sandbox.Identity{}, "out")
	if err != nil || len(entries) != 1 || entries[0].Name != "report.txt" {
		t.Fatalf("list: %+v, %v", entries, err)
	}
	rootEntries, err := client.List(ctx, sandbox.Identity{}, "")
	if err != nil {
		t.Fatalf("list root: %v", err)
	}
	foundOut := false
	for _, entry := range rootEntries {
		if entry.Name == "out" && entry.IsDir {
			foundOut = true
		}
	}
	if !foundOut {
		t.Fatalf("workspace root listing missing out/: %+v", rootEntries)
	}

	key, _ := sandbox.NewIdentity("alice").CanonicalKey()
	if err := client.DeleteWorkspace(ctx, sandbox.Identity{}); err != nil {
		t.Fatalf("delete workspace: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.Root, "workspaces", key)); !os.IsNotExist(err) {
		t.Fatal("workspace still exists")
	}
}

func TestUnsupportedContentType(t *testing.T) {
	ts, _, _, _ := newTestServer(t, nil)
	request, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/exec", strings.NewReader("echo hi"))
	request.Header.Set("Content-Type", "text/plain")
	request.Header.Set("Authorization", "Bearer test-key")
	request.Header.Set("X-Runbox-Identity", "alice")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("status %d, want 415", response.StatusCode)
	}
}

func TestRequestTooLarge(t *testing.T) {
	_, client, _, _ := newTestServer(t, func(cfg *config.Config) {
		cfg.MaxRequestBytes = 1024
		cfg.MaxUploadBytes = 512
	})
	payload := bytes.Repeat([]byte("x"), 2048)
	_, err := client.Upload(context.Background(), "big.txt", bytes.NewReader(payload), int64(len(payload)))
	var apiErr *sandbox.Error
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413, got %v", err)
	}
}

func TestExecRejectsDuplicateCommandField(t *testing.T) {
	ts, _, _, _ := newTestServer(t, nil)
	boundary := "----rbtest"
	body := strings.Join([]string{
		"--" + boundary,
		`Content-Disposition: form-data; name="command"`, "", "true",
		"--" + boundary,
		`Content-Disposition: form-data; name="command"`, "", "touch out/smuggled",
		"--" + boundary + "--", "",
	}, "\r\n")

	req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/exec", strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer test-key")
	req.Header.Set("X-Runbox-Identity", "alice")
	req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", response.StatusCode)
	}
}

func TestSkipOutputsLeavesFilesAndStreamsUnchanged(t *testing.T) {
	_, client, _, _ := newTestServer(t, nil)
	ctx := t.Context()
	path := "out/unlisted.txt"
	cmd := writeCommand(path, "unlisted")
	check := func(result *sandbox.Result, err error) {
		t.Helper()
		if err != nil || result.ExitCode != 0 || result.Files == nil || len(result.Files) != 0 {
			t.Fatalf("result=%+v err=%v", result, err)
		}
		data, err := client.ReadPath(ctx, sandbox.Identity{}, path)
		if err != nil || strings.TrimSpace(string(data)) != "unlisted" {
			t.Fatalf("artifact=%q err=%v", data, err)
		}
	}
	check(client.Run(ctx, sandbox.ExecRequest{Command: cmd, SkipOutputs: true}))
	check(client.Run(ctx, sandbox.ExecRequest{Command: cmd, SkipOutputs: true, Files: []sandbox.FileUpload{{Path: "in/a", Reader: strings.NewReader("abc")}}}))
	check(client.Stream(ctx, sandbox.Command{Command: cmd, SkipOutputs: true}, func(sandbox.Event) error { return nil }))
}
