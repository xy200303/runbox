package server

import (
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/infrastructure/cache"
	"github.com/xy200303/runbox/internal/runner"
	"github.com/xy200303/runbox/sdk/go"
)

func testConfig(t *testing.T) config.Config {
	t.Helper()
	cfg := config.Defaults()
	cfg.Addr = ":0"
	cfg.Token = "test-key"
	// A Linux runner started as root drops to the identity UID. A nested
	// t.TempDir has a private parent which the child cannot traverse.
	root, err := os.MkdirTemp("", "runbox-server-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	cfg.Root = root
	cfg.MaxRequestBytes = 4 << 20
	cfg.MaxUploadBytes = 1 << 20
	cfg.UIDMax = 20100
	cfg.AllowMissingCapabilities = true
	cfg.Version = "test"
	return cfg
}

func newTestServer(t *testing.T, mutate func(*config.Config)) (*httptest.Server, *sandbox.Client, *runner.Runner, config.Config) {
	t.Helper()
	cfg := testConfig(t)
	if mutate != nil {
		mutate(&cfg)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	executor, err := runner.New(cfg.Runner, logger)
	if err != nil {
		t.Fatalf("runner: %v", err)
	}
	t.Cleanup(func() { _ = executor.Close() })
	tokens, err := auth.Open(executor.State().DB(), auth.Bootstrap{BusinessToken: cfg.Token})
	if err != nil {
		t.Fatal(err)
	}
	app := New(cfg, executor, tokens, cache.Memory(), logger)
	ts := httptest.NewServer(app.Handler())
	t.Cleanup(ts.Close)
	client, err := sandbox.NewClient(sandbox.ClientOptions{
		BaseURL:  ts.URL,
		Token:    cfg.Token,
		Identity: sandbox.NewIdentity("alice"),
	})
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	return ts, client, executor, cfg
}

func echoCommand(text string) string {
	if runtime.GOOS == "windows" {
		return "echo " + text
	}
	return "printf '%s\\n' " + shellQuote(text)
}

func writeCommand(relPath, content string) string {
	if runtime.GOOS == "windows" {
		return "echo " + content + "> " + filepath.FromSlash(relPath)
	}
	return "printf '%s' " + shellQuote(content) + " > " + relPath
}

func catCommand(relPath string) string {
	if runtime.GOOS == "windows" {
		return "type " + filepath.FromSlash(relPath)
	}
	return "cat " + shellQuote(relPath)
}

func exitCommand(code int) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("exit /b %d", code)
	}
	return fmt.Sprintf("exit %d", code)
}

func sleepCommand() string {
	if runtime.GOOS == "windows" {
		return "ping -n 6 127.0.0.1 >nul"
	}
	return "sleep 5"
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
