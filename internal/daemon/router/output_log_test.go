package router_test

import (
	"context"
	"errors"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/shared/config"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func readWorkspaceFile(t *testing.T, client *sandbox.Client, rel string) string {
	t.Helper()
	reader, _, err := client.OpenPath(context.Background(), sandbox.Identity{}, rel)
	if err != nil {
		t.Fatalf("open %s: %v", rel, err)
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

func TestExecOutputLimitsAndExplicitLog(t *testing.T) {
	_, client, _, _ := newTestServer(t, nil)
	ctx := context.Background()
	content := "one\ntwo\nthree\n"
	uploaded, err := client.Upload(ctx, "lines.txt", strings.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}

	result, err := client.Run(ctx, sandbox.ExecRequest{
		Command:        catCommand(uploaded.Path),
		Timeout:        10 * time.Second,
		MaxOutputLines: 10,
		MaxOutputBytes: 4096,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.OutputTruncated || result.LogPath != "" {
		t.Fatalf("small output should stay inline: %+v", result)
	}
	if result.OutputLines != 3 || result.OutputBytes != int64(len(content)) {
		t.Fatalf("output stats = %d lines, %d bytes; want 3, %d", result.OutputLines, result.OutputBytes, len(content))
	}
	if result.Stdout != content {
		t.Fatalf("stdout = %q, want %q", result.Stdout, content)
	}

	result, err = client.Run(ctx, sandbox.ExecRequest{
		Command:   catCommand(uploaded.Path),
		Timeout:   10 * time.Second,
		OutputLog: "work/run.log",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.LogPath != "work/run.log" || result.OutputTruncated {
		t.Fatalf("explicit log result = %+v", result)
	}
	if got := readWorkspaceFile(t, client, "work/run.log"); got != content {
		t.Fatalf("log = %q, want %q", got, content)
	}
}

func TestExecOutputSpillsOnLinesAndBytes(t *testing.T) {
	_, client, _, _ := newTestServer(t, nil)
	ctx := context.Background()
	content := strings.Repeat("line\n", 5)
	uploaded, err := client.Upload(ctx, "five-lines.txt", strings.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}

	result, err := client.Run(ctx, sandbox.ExecRequest{
		Command:        catCommand(uploaded.Path),
		Timeout:        10 * time.Second,
		MaxOutputLines: 2,
		MaxOutputBytes: 4096,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.OutputTruncated || result.LogPath == "" {
		t.Fatalf("line overflow did not spill: %+v", result)
	}
	if result.OutputLines != 5 || result.OutputBytes != int64(len(content)) {
		t.Fatalf("output stats = %d lines, %d bytes; want 5, %d", result.OutputLines, result.OutputBytes, len(content))
	}
	if strings.Contains(result.Stdout, content) || !strings.Contains(result.Stdout, "bytes truncated") {
		t.Fatalf("inline preview was not bounded: %q", result.Stdout)
	}
	if got := readWorkspaceFile(t, client, result.LogPath); got != content {
		t.Fatalf("line log = %q, want %q", got, content)
	}

	large := strings.Repeat("abcdefghij", 20) + "\n"
	uploaded, err = client.Upload(ctx, "large.txt", strings.NewReader(large), int64(len(large)))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	result, err = client.Run(ctx, sandbox.ExecRequest{
		Command:        catCommand(uploaded.Path),
		Timeout:        10 * time.Second,
		MaxOutputBytes: 64,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.OutputTruncated || result.LogPath == "" {
		t.Fatalf("byte overflow did not spill: %+v", result)
	}
	if result.OutputBytes != int64(len(large)) || len(result.Stdout) >= len(large) {
		t.Fatalf("byte stats/preview = %d bytes, preview %d", result.OutputBytes, len(result.Stdout))
	}
	if got := readWorkspaceFile(t, client, result.LogPath); got != large {
		t.Fatalf("byte log length = %d, want %d", len(got), len(large))
	}
}

func TestStreamOutputStopsInlineAndSpills(t *testing.T) {
	_, client, _, _ := newTestServer(t, nil)
	ctx := context.Background()
	content := strings.Repeat("stream\n", 5)
	uploaded, err := client.Upload(ctx, "stream-lines.txt", strings.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}

	var inline strings.Builder
	result, err := client.Stream(ctx, sandbox.Command{
		Command:        catCommand(uploaded.Path),
		TimeoutSeconds: 10,
		MaxOutputLines: 2,
		MaxOutputBytes: 4096,
	}, func(event sandbox.Event) error {
		if event.Type == "stdout" || event.Type == "stderr" {
			inline.WriteString(event.Data)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatal("missing stream result")
	}
	if !result.OutputTruncated || result.LogPath == "" {
		t.Fatalf("stream overflow did not spill: %+v", result)
	}
	if inline.String() != "stream\nstream\n" {
		t.Fatalf("inline stream = %q, want the first two lines", inline.String())
	}
	if result.OutputPreview == "" || !strings.Contains(result.OutputPreview, "bytes truncated") {
		t.Fatalf("stream preview = %q", result.OutputPreview)
	}
	if got := readWorkspaceFile(t, client, result.LogPath); got != content {
		t.Fatalf("stream log = %q, want %q", got, content)
	}
}

func TestExecOutputLogCapMarksTruncated(t *testing.T) {
	_, client, _, _ := newTestServer(t, func(cfg *config.Config) {
		cfg.MaxOutputBytes = 64
	})
	ctx := context.Background()
	content := strings.Repeat("x", 128)
	uploaded, err := client.Upload(ctx, "cap.txt", strings.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	result, err := client.Run(ctx, sandbox.ExecRequest{
		Command:   catCommand(uploaded.Path),
		Timeout:   10 * time.Second,
		OutputLog: "cap.log",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.LogPath != "cap.log" || !result.LogTruncated || result.OutputTruncated {
		t.Fatalf("capped log result = %+v", result)
	}
	if got := readWorkspaceFile(t, client, "cap.log"); len(got) != 64 {
		t.Fatalf("log length = %d, want 64", len(got))
	}
}

func TestJobOutputSpillsToLog(t *testing.T) {
	_, client, _, _ := newTestServer(t, nil)
	ctx := context.Background()
	content := strings.Repeat("job\n", 6)
	uploaded, err := client.Upload(ctx, "job-lines.txt", strings.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	job, err := client.StartJob(ctx, sandbox.Command{
		Command:        catCommand(uploaded.Path),
		TimeoutSeconds: 10,
		MaxOutputLines: 2,
		MaxOutputBytes: 4096,
	})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		job, err = client.Job(ctx, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if job.Status != "running" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if job.Status != "succeeded" || job.LogPath == "" {
		t.Fatalf("job result = %+v", job)
	}
	if job.OutputLines != 6 || job.OutputBytes != int64(len(content)) {
		t.Fatalf("job stats = %d lines, %d bytes", job.OutputLines, job.OutputBytes)
	}
	if got := readWorkspaceFile(t, client, job.LogPath); got != content {
		t.Fatalf("job log = %q, want %q", got, content)
	}
}

func TestSessionOutputSpillsToLog(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("stateful interpreters are not available on Windows")
	}
	_, client, _, _ := newTestServer(t, nil)
	ctx := context.Background()
	content := strings.Repeat("session\n", 5)
	uploaded, err := client.Upload(ctx, "session-lines.txt", strings.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	session, err := client.CreateSession(ctx, sandbox.SessionOptions{Runtime: "shell", IdleTimeoutSeconds: 30, LifetimeSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = client.CloseSession(context.Background(), session.ID) }()
	result, err := client.ExecSession(ctx, session.ID, sandbox.SessionCode{
		Code:           "cat " + uploaded.Path,
		TimeoutSeconds: 10,
		MaxOutputLines: 2,
		MaxOutputBytes: 4096,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.OutputTruncated || result.LogPath == "" {
		t.Fatalf("session overflow did not spill: %+v", result)
	}
	if got := readWorkspaceFile(t, client, result.LogPath); got != content {
		t.Fatalf("session log = %q, want %q", got, content)
	}
}

func TestExecTimeoutCarriesOutputLog(t *testing.T) {
	_, client, _, _ := newTestServer(t, nil)
	ctx := context.Background()
	content := strings.Repeat("timeout\n", 4)
	uploaded, err := client.Upload(ctx, "timeout-lines.txt", strings.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	wait := "sleep 5"
	if runtime.GOOS == "windows" {
		wait = "ping -n 5 127.0.0.1 >nul"
	}
	_, err = client.Run(ctx, sandbox.ExecRequest{
		Command:        catCommand(uploaded.Path) + " && " + wait,
		Timeout:        time.Second,
		MaxOutputLines: 2,
		MaxOutputBytes: 4096,
	})
	var apiErr *sandbox.Error
	if !errors.As(err, &apiErr) || apiErr.Status != 409 || apiErr.Code != "timeout" {
		t.Fatalf("err = %#v", err)
	}
	if apiErr.LogPath == "" {
		t.Fatalf("timeout error lost the output log: %+v", apiErr)
	}
	if got := readWorkspaceFile(t, client, apiErr.LogPath); got != content {
		t.Fatalf("timeout log = %q, want %q", got, content)
	}
}
