package router_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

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
		Command:         catCommand(uploaded.Path),
		Timeout:         10 * time.Second,
		MaxOutputLines:  10,
		MaxOutputTokens: 4096,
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

func TestExecOutputSpillsOnLinesAndTokens(t *testing.T) {
	_, client, _, _ := newTestServer(t, nil)
	ctx := context.Background()
	content := strings.Repeat("line\n", 5)
	uploaded, err := client.Upload(ctx, "five-lines.txt", strings.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}

	result, err := client.Run(ctx, sandbox.ExecRequest{
		Command:         catCommand(uploaded.Path),
		Timeout:         10 * time.Second,
		MaxOutputLines:  2,
		MaxOutputTokens: 4096,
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
	if result.Stdout != "line\nline\n" {
		t.Fatalf("inline preview was not bounded: %q", result.Stdout)
	}
	if got := readWorkspaceFile(t, client, result.LogPath); got != content {
		t.Fatalf("line log = %q, want %q", got, content)
	}

	large := strings.Repeat("hello world\n", 40) + "\n"
	uploaded, err = client.Upload(ctx, "large.txt", strings.NewReader(large), int64(len(large)))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	result, err = client.Run(ctx, sandbox.ExecRequest{
		Command:         catCommand(uploaded.Path),
		Timeout:         10 * time.Second,
		MaxOutputTokens: 64,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.OutputTruncated || result.LogPath == "" {
		t.Fatalf("token overflow did not spill: %+v", result)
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
		Command:         catCommand(uploaded.Path),
		TimeoutSeconds:  10,
		MaxOutputLines:  2,
		MaxOutputTokens: 4096,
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
	if result.OutputPreview != inline.String() {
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
		Command:         catCommand(uploaded.Path),
		TimeoutSeconds:  10,
		MaxOutputLines:  2,
		MaxOutputTokens: 4096,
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
	if _, err := client.ExecSession(ctx, session.ID, sandbox.SessionCode{Code: "echo never", Secrets: map[string]string{"invalid key": "dummy"}, OutputLog: uploaded.Path}); err == nil {
		t.Fatal("invalid secrets accepted")
	}
	if got := readWorkspaceFile(t, client, uploaded.Path); got != content {
		t.Fatal("rejected call overwrote its log")
	}
	result, err := client.ExecSession(ctx, session.ID, sandbox.SessionCode{
		Code:            "cat " + uploaded.Path,
		TimeoutSeconds:  10,
		MaxOutputLines:  2,
		MaxOutputTokens: 4096,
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
		Command:         catCommand(uploaded.Path) + " && " + wait,
		Timeout:         time.Second,
		MaxOutputLines:  2,
		MaxOutputTokens: 4096,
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

func TestTerminalOutputTokenLimit(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("PTY requires Linux")
	}
	_, client, _, _ := newTestServer(t, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	terminal, err := client.OpenTerminal(ctx, sandbox.Event{Command: "printf 'hello world'", MaxOutputTokens: 1, MaxOutputLines: 2, LogOnOverflow: true})
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	var out strings.Builder
	for {
		e, err := terminal.Receive(ctx)
		if err != nil {
			t.Fatal(err)
		}
		switch e.Type {
		case "output":
			out.WriteString(e.Data)
		case "exit":
			if out.String() != "hello world" || e.Result == nil || !e.Result.OutputTruncated || e.Result.OutputPreview != " world" || e.Result.ExitCode != 0 || !strings.HasPrefix(e.Result.LogPath, ".logs/terminal_") {
				t.Fatalf("output=%q result=%+v", out.String(), e.Result)
			}
			if log := readWorkspaceFile(t, client, e.Result.LogPath); log != "hello world" {
				t.Fatalf("log=%q", log)
			}
			return
		default:
			t.Fatalf("event=%+v", e)
		}
	}
}

func TestTextTokenContinuation(t *testing.T) {
	_, client, _, _ := newTestServer(t, nil)
	ctx := t.Context()
	const skip = "first\n"
	const body = "hello world\n中文混排🌍abc\r\n再见!"
	if err := client.WriteText(ctx, "page.txt", skip+body); err != nil {
		t.Fatal(err)
	}
	q := sandbox.TextRange{StartLine: 2, MaxLines: 1, MaxTokens: 1}
	page, err := client.ReadText(ctx, "page.txt", q)
	if err != nil || page.Content != "hello" || page.NextByte != len(skip+"hello") || page.StartLine != 2 || page.EndLine != 2 || page.TotalLines != 4 {
		t.Fatalf("first page=%+v err=%v", page, err)
	}
	complete := page.Content
	for page.NextByte > 0 {
		offset := page.NextByte
		page, err = client.ReadText(ctx, "page.txt", sandbox.TextRange{Offset: offset, MaxLines: 1, MaxTokens: 4})
		if err != nil || page.StartByte != offset || page.Content == "" || page.EndLine != page.StartLine || (page.NextByte != 0 && page.NextByte != offset+len(page.Content)) {
			t.Fatalf("continuation=%+v err=%v", page, err)
		}
		complete += page.Content
		if len(complete) > len(body) {
			t.Fatal("continuation repeated text")
		}
	}
	if complete != body {
		t.Fatalf("reassembled=%q", complete)
	}
	for _, q := range []sandbox.TextRange{{MaxTokens: -1}, {MaxLines: -1}} {
		if _, err := client.ReadText(ctx, "page.txt", q); err == nil {
			t.Fatalf("accepted %+v", q)
		}
	}
}

func TestStreamOutputOneToken(t *testing.T) {
	_, client, _, _ := newTestServer(t, nil)
	ctx := t.Context()
	if err := client.WriteText(ctx, "sample.txt", "hello world"); err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	result, err := client.Stream(ctx, sandbox.Command{Command: catCommand("sample.txt"), MaxOutputTokens: 1}, func(e sandbox.Event) error { output.WriteString(e.Data); return nil })
	if err != nil || output.String() != "hello" || result.OutputPreview != "hello" || !result.OutputTruncated {
		t.Fatalf("stream=%q result=%+v err=%v", output.String(), result, err)
	}
	if log := readWorkspaceFile(t, client, result.LogPath); log != "hello world" {
		t.Fatalf("log=%q", log)
	}
}

func TestTextTokensViaMCP(t *testing.T) {
	_, client, _, _ := newTestServer(t, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := client.WriteText(ctx, "tokens.txt", "hello world\nagain"); err != nil {
		t.Fatal(err)
	}
	session, err := client.ConnectMCP(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for _, tc := range []struct {
		name, field string
		args        map[string]any
	}{
		{"read_file", "content", map[string]any{"path": "tokens.txt", "max_lines": 1, "max_tokens": 1}},
		{"execute_command", "stdout", map[string]any{"command": catCommand("tokens.txt"), "max_output_lines": 1, "max_output_tokens": 1}},
	} {
		resp, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tc.name, Arguments: tc.args})
		if err != nil || resp.IsError {
			t.Fatalf("%s: %v %+v", tc.name, err, resp)
		}
		data, err := json.Marshal(resp.StructuredContent)
		var body map[string]any
		if err != nil || json.Unmarshal(data, &body) != nil || body[tc.field] != "hello" {
			t.Fatalf("%s: %v %s", tc.name, err, data)
		}
		if tc.name == "read_file" && body["next_byte"] != float64(5) {
			t.Fatalf("bad continuation: %s", data)
		}
		if tc.name == "execute_command" && body["output_truncated"] != true {
			t.Fatalf("missing truncation flag: %s", data)
		}
	}
}
