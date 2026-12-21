package runner

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/workspace"
	"github.com/xy200303/runbox/sdk/go"
)

func TestSaveFileIsolation(t *testing.T) {
	executor := newTestRunner(t, nil)
	filePath, err := executor.SaveFile(context.Background(), testID("alice"), "hello.txt", strings.NewReader("hi"), 2)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	reader, name, err := executor.OpenPath(context.Background(), testID("alice"), filePath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if name != "hello.txt" || readAll(t, reader) != "hi" {
		t.Fatalf("unexpected file %q", name)
	}
	if _, _, err := executor.OpenPath(context.Background(), testID("bob"), filePath); err == nil {
		t.Fatal("another identity must not read the file")
	}
	if _, _, err := executor.OpenPath(context.Background(), testID("other"), filePath); err == nil {
		t.Fatal("another identity must not read the file")
	}
}

func TestUploadLimit(t *testing.T) {
	executor := newTestRunner(t, func(options *config.Runner) { options.MaxUploadBytes = 8 })
	if _, err := executor.SaveFile(context.Background(), testID("alice"), "big.txt", strings.NewReader("0123456789"), 10); apiCode(t, err) != "too_large" {
		t.Fatalf("expected too_large, got %v", err)
	}
	// A lying size must still be caught by the limit reader.
	if _, err := executor.SaveFile(context.Background(), testID("alice"), "big.txt", strings.NewReader("0123456789"), 0); apiCode(t, err) != "too_large" {
		t.Fatalf("expected too_large, got %v", err)
	}
}

func TestOpenPathRejectsEscapes(t *testing.T) {
	executor := newTestRunner(t, nil)
	if _, err := executor.SaveFile(context.Background(), testID("alice"), "ok.txt", strings.NewReader("ok"), 2); err != nil {
		t.Fatalf("save: %v", err)
	}
	for _, candidate := range []string{"../ok.txt", "/etc/passwd", `..\ok.txt`, `C:\Windows\win.ini`, "files/../../ok.txt"} {
		if _, _, err := executor.OpenPath(context.Background(), testID("alice"), candidate); err == nil {
			t.Fatalf("path %q must be rejected", candidate)
		}
	}
	reader, name, err := executor.OpenPath(context.Background(), testID("alice"), "files/ok.txt")
	if err != nil {
		t.Fatalf("open valid path: %v", err)
	}
	if name != "ok.txt" || readAll(t, reader) != "ok" {
		t.Fatal("unexpected content for valid path")
	}
}

func TestOpenPathRejectsSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs extra privileges on Windows")
	}
	executor := newTestRunner(t, nil)
	if _, err := executor.SaveFile(context.Background(), testID("alice"), "ok.txt", strings.NewReader("ok"), 2); err != nil {
		t.Fatalf("save: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	dir := executor.workspace(testKey(t, "alice"))
	before, err := workspace.Scan(dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "out", "leak.txt")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, _, err := executor.OpenPath(context.Background(), testID("alice"), "out/leak.txt"); err == nil {
		t.Fatal("a symlink pointing outside the workspace must be rejected")
	}
	outputs := before.Collect(20, 1024)
	for _, output := range outputs {
		if output.Name == "leak.txt" {
			t.Fatal("symlinks must not be reported as outputs")
		}
	}
}

func TestUploadOverwrite(t *testing.T) {
	executor := newTestRunner(t, nil)
	ctx := context.Background()
	if _, err := executor.SaveFile(ctx, testID("alice"), "same.txt", strings.NewReader("one"), 3); err != nil {
		t.Fatalf("first save: %v", err)
	}
	second, err := executor.SaveFile(ctx, testID("alice"), "same.txt", strings.NewReader("two"), 3)
	if err != nil {
		t.Fatalf("second save: %v", err)
	}
	reader, _, err := executor.OpenPath(ctx, testID("alice"), second)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if got := readAll(t, reader); got != "two" {
		t.Fatalf("overwrite content = %q", got)
	}
}

func TestWorkspaceReplacesSymlinkedSubdir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs extra privileges on Windows")
	}
	executor := newTestRunner(t, nil)
	if _, err := executor.SaveFile(context.Background(), testID("alice"), "seed.txt", strings.NewReader("seed"), 4); err != nil {
		t.Fatalf("save: %v", err)
	}
	workspace := executor.workspace(testKey(t, "alice"))
	outside := t.TempDir()
	filesDir := filepath.Join(workspace, "files")
	if err := os.RemoveAll(filesDir); err != nil {
		t.Fatalf("remove files dir: %v", err)
	}
	if err := os.Symlink(outside, filesDir); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := executor.SaveFile(context.Background(), testID("alice"), "new.txt", strings.NewReader("data"), 4); err != nil {
		t.Fatalf("save through symlink: %v", err)
	}
	info, err := os.Lstat(filesDir)
	if err != nil {
		t.Fatalf("lstat files: %v", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		t.Fatal("files/ was not replaced with a real directory")
	}
	if _, err := os.Stat(filepath.Join(outside, "new.txt")); !os.IsNotExist(err) {
		t.Fatal("upload escaped through the symlinked directory")
	}
}

func TestOpenPathRejectsFIFOWithoutBlocking(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("FIFOs are a POSIX feature")
	}
	r := newTestRunner(t, nil)
	identity := sandbox.TokenIdentity("fifo")
	if _, err := r.Exec(context.Background(), identity, "mkdir -p out && mkfifo out/pipe", 0); err != nil {
		t.Fatalf("prepare fifo: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		reader, _, err := r.OpenPath(context.Background(), identity, "out/pipe")
		if err == nil {
			reader.Close()
		}
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("downloading a FIFO must fail")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("OpenPath blocked on a FIFO")
	}
}
