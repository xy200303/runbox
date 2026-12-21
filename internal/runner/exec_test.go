package runner

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/sdk/go"
)

func TestExecOutputs(t *testing.T) {
	executor := newTestRunner(t, nil)
	ctx := context.Background()
	result, err := executor.Exec(ctx, testID("alice"), writeCommand("out/report.txt", "data"), 10*time.Second)
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("exit code %d: %s", result.ExitCode, result.Stdout)
	}
	if len(result.Files) != 1 || result.Files[0].Name != "report.txt" {
		t.Fatalf("unexpected outputs: %+v", result.Files)
	}
	output := result.Files[0]
	reader, _, err := executor.OpenPath(context.Background(), testID("alice"), output.Path)
	if err != nil {
		t.Fatalf("open output: %v", err)
	}
	if !strings.Contains(readAll(t, reader), "data") {
		t.Fatal("output content missing")
	}
	reader, _, err = executor.OpenPath(context.Background(), testID("alice"), "out/report.txt")
	if err != nil {
		t.Fatalf("open path: %v", err)
	}
	if !strings.Contains(readAll(t, reader), "data") {
		t.Fatal("path content missing")
	}
	entries, err := executor.List(context.Background(), testID("alice"), "out")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "report.txt" || entries[0].IsDir {
		t.Fatalf("unexpected listing: %+v", entries)
	}

	if err := executor.DeleteWorkspace(context.Background(), testID("alice")); err != nil {
		t.Fatalf("delete workspace: %v", err)
	}
	if _, err := os.Stat(executor.workspace(testKey(t, "alice"))); !os.IsNotExist(err) {
		t.Fatal("workspace still exists")
	}
}

func TestExecInputs(t *testing.T) {
	executor := newTestRunner(t, nil)
	filePath, err := executor.SaveFile(context.Background(), testID("alice"), "hello.txt", strings.NewReader("from-upload"), 11)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	result, err := executor.Exec(context.Background(), testID("alice"), catCommand(filePath), 10*time.Second)
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !strings.Contains(result.Stdout, "from-upload") {
		t.Fatalf("input not visible: %q", result.Stdout)
	}
}

func TestExecExitCodeAndStderr(t *testing.T) {
	executor := newTestRunner(t, nil)
	ctx := context.Background()
	result, err := executor.Exec(ctx, testID("alice"), stderrCommand("oops"), 10*time.Second)
	if err != nil {
		t.Fatalf("stderr exec: %v", err)
	}
	if !strings.Contains(result.Stdout, "oops") {
		t.Fatalf("stderr not captured: %q", result.Stdout)
	}
	result, err = executor.Exec(ctx, testID("alice"), exitCommand(7), 10*time.Second)
	if err != nil {
		t.Fatalf("exit exec: %v", err)
	}
	if result.ExitCode != 7 {
		t.Fatalf("exit code = %d, want 7", result.ExitCode)
	}
}

func TestExecTimeout(t *testing.T) {
	executor := newTestRunner(t, nil)
	started := time.Now()
	_, err := executor.Exec(context.Background(), testID("alice"), sleepCommand(), 200*time.Millisecond)
	if apiCode(t, err) != "timeout" {
		t.Fatalf("expected timeout, got %v", err)
	}
	if elapsed := time.Since(started); elapsed > 6*time.Second {
		t.Fatalf("timeout took too long: %s", elapsed)
	}
}

func TestExecBusy(t *testing.T) {
	executor := newTestRunner(t, func(options *config.Runner) { options.MaxConcurrency = 1 })
	executor.sem <- struct{}{}
	defer func() { <-executor.sem }()
	_, err := executor.Exec(context.Background(), testID("alice"), echoCommand("hi"), time.Second)
	if apiCode(t, err) != "busy" {
		t.Fatalf("expected busy, got %v", err)
	}
}

func TestExecQuota(t *testing.T) {
	executor := newTestRunner(t, func(options *config.Runner) { options.QuotaBytes = 16 })
	if _, err := executor.SaveFile(context.Background(), testID("alice"), "big.txt", strings.NewReader(strings.Repeat("x", 64)), 64); err != nil {
		t.Fatalf("save: %v", err)
	}
	_, err := executor.Exec(context.Background(), testID("alice"), echoCommand("hi"), time.Second)
	if apiCode(t, err) != "quota_exceeded" {
		t.Fatalf("expected quota_exceeded, got %v", err)
	}
}

func TestNestedOutput(t *testing.T) {
	executor := newTestRunner(t, nil)
	result, err := executor.Exec(context.Background(), testID("alice"), nestedOutputCommand(), 10*time.Second)
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if len(result.Files) != 1 || result.Files[0].Name != "sub/n.txt" {
		t.Fatalf("unexpected nested outputs: %+v", result.Files)
	}
	reader, _, err := executor.OpenPath(context.Background(), testID("alice"), result.Files[0].Path)
	if err != nil {
		t.Fatalf("open nested: %v", err)
	}
	if !strings.Contains(readAll(t, reader), "nested") {
		t.Fatal("nested output content missing")
	}
}

func TestOutputFileCap(t *testing.T) {
	executor := newTestRunner(t, func(options *config.Runner) { options.MaxOutputFiles = 1 })
	result, err := executor.Exec(context.Background(), testID("alice"), twoOutputsCommand(), 10*time.Second)
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if len(result.Files) != 1 {
		t.Fatalf("output cap ignored: %+v", result.Files)
	}
}

func TestConcurrentIdentities(t *testing.T) {
	executor := newTestRunner(t, func(options *config.Runner) { options.MaxConcurrency = 2 })
	var wait sync.WaitGroup
	errs := make(chan error, 2)
	for _, identity := range []string{"alice", "bob"} {
		wait.Add(1)
		go func(identity string) {
			defer wait.Done()
			_, err := executor.Exec(context.Background(), testID(identity), echoCommand("hi"), 5*time.Second)
			errs <- err
		}(identity)
	}
	wait.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent exec: %v", err)
		}
	}
}

func TestExecLimitBoundaries(t *testing.T) {
	executor := newTestRunner(t, func(options *config.Runner) {
		options.MaxCommandBytes = 8
	})
	ctx := context.Background()
	_, err := executor.Exec(ctx, testID("alice"), "echo 12345", time.Second)
	if apiCode(t, err) != "bad_request" {
		t.Fatalf("expected command limit error, got %v", err)
	}
}

func TestExecRejectsNULByte(t *testing.T) {
	r := newTestRunner(t, nil)
	_, err := r.Exec(context.Background(), sandbox.TokenIdentity("nul"), "echo a\x00b", 0)
	if code := apiCode(t, err); code != "bad_request" {
		t.Fatalf("code = %q, want bad_request", code)
	}
}

func TestConsecutiveCommandsOnlyReturnChangedOutputs(t *testing.T) {
	r := newTestRunner(t, nil)
	id := testID("alice")
	for _, tc := range []struct {
		command string
		count   int
	}{
		{writeCommand("out/a.txt", "a"), 1},
		{echoCommand("unchanged"), 0},
		{writeCommand("out/a.txt", "updated"), 1},
	} {
		result, err := r.Exec(context.Background(), id, tc.command, 0)
		if err != nil {
			t.Fatal(err)
		}
		if result.ExitCode != 0 || len(result.Files) != tc.count {
			t.Fatalf("%q: %+v", tc.command, result)
		}
	}
}
