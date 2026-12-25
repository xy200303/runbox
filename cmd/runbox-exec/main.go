// Command runbox-exec runs inside a sandbox container and serves verified
// execution requests over a bind-mounted Unix domain socket.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/execauth"
	"github.com/xy200303/runbox/internal/runner"
	"github.com/xy200303/runbox/internal/server"
)

var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	check := flag.Bool("check", false, "validate executor configuration and exit")
	socketPath := flag.String("socket", envOr("RUNBOX_EXEC_SOCKET", "/run/runbox-sock/exec.sock"), "Unix domain socket path")
	rootDir := flag.String("root", envOr("RUNBOX_ROOT", "/workspace"), "workspace mount root")
	tenantMode := flag.String("tenant-mode", envOr("RUNBOX_TENANT_MODE", runner.TenantMulti), "multi or single")
	subject := flag.String("subject", os.Getenv("RUNBOX_EXEC_SUBJECT"), "bound identity hash in single-tenant mode")
	containerID := flag.String("container-id", os.Getenv("RUNBOX_CONTAINER_ID"), "container identifier expected in tokens")
	pubKey := flag.String("public-key", os.Getenv("RUNBOX_EXEC_PUBLIC_KEY"), "hex-encoded Ed25519 host public key")
	oneShot := flag.Bool("one-shot", boolEnv("RUNBOX_ONE_SHOT"), "exit after completing the first workspace request")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}

	os.Unsetenv("RUNBOX_EXEC_PUBLIC_KEY")
	cfg := config.Defaults()
	if version != "dev" {
		cfg.Version = version
	}
	cfg.Root = *rootDir
	if strings.EqualFold(strings.TrimSpace(os.Getenv("RUNBOX_ALLOW_MISSING_CAPS")), "1") ||
		strings.EqualFold(strings.TrimSpace(os.Getenv("RUNBOX_ALLOW_MISSING_CAPS")), "true") {
		cfg.AllowMissingCapabilities = true
	}
	if v := strings.TrimSpace(os.Getenv("RUNBOX_CGROUP_ROOT")); v != "" {
		cfg.CgroupRoot = v
	}
	if v := strings.TrimSpace(os.Getenv("RUNBOX_PIP_INDEX")); v != "" {
		cfg.PipIndex = v
	}
	if v := strings.TrimSpace(os.Getenv("RUNBOX_NPM_REGISTRY")); v != "" {
		cfg.NpmRegistry = v
	}

	verifier, err := execauth.NewVerifier(*pubKey, *containerID, *tenantMode)
	if err != nil {
		fmt.Fprintln(os.Stderr, "runbox-exec:", err)
		os.Exit(2)
	}
	if strings.TrimSpace(*socketPath) == "" {
		fmt.Fprintln(os.Stderr, "runbox-exec: socket path is required")
		os.Exit(2)
	}
	if err := cfg.Runner.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, "runbox-exec:", err)
		os.Exit(2)
	}
	if *check {
		fmt.Printf("configuration ok (version=%s, socket=%s, mode=%s)\n", cfg.Version, *socketPath, *tenantMode)
		return
	}

	logger := newLogger(envOr("RUNBOX_LOG_FORMAT", "text"))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := serveExecutor(ctx, cfg, *socketPath, runner.StatelessConfig{
		TenantMode: *tenantMode,
		Subject:    strings.TrimSpace(*subject),
	}, verifier, *containerID, *oneShot, logger); err != nil {
		logger.Error("runbox-exec stopped", "error", err)
		os.Exit(1)
	}
	logger.Info("runbox-exec stopped")
}

func serveExecutor(
	ctx context.Context,
	cfg config.Config,
	socketPath string,
	mode runner.StatelessConfig,
	verifier *execauth.Verifier,
	containerID string,
	oneShot bool,
	logger *slog.Logger,
) error {
	r, err := runner.OpenStateless(cfg.Runner, mode, logger)
	if err != nil {
		return fmt.Errorf("initialize stateless runner: %w", err)
	}
	defer r.Close()

	parent := filepath.Dir(socketPath)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return fmt.Errorf("prepare socket directory: %w", err)
	}
	_ = os.Remove(socketPath)
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		return fmt.Errorf("listen unix socket: %w", err)
	}
	defer func() {
		_ = listener.Close()
		_ = os.Remove(socketPath)
	}()
	if runtime.GOOS != "windows" {
		if err := os.Chmod(socketPath, 0600); err != nil {
			return fmt.Errorf("chmod unix socket: %w", err)
		}
	}

	oneShotDone := make(chan struct{}, 1)
	srv := server.NewExecutor(cfg, r, server.ExecutorOptions{
		Verifier:    verifier,
		ContainerID: containerID,
		OneShot:     oneShot,
		OnOneShotDone: func() {
			select {
			case oneShotDone <- struct{}{}:
			default:
			}
		},
	}, logger)

	httpServer := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		logger.Info("runbox-exec listening", "socket", socketPath, "tenant_mode", mode.TenantMode, "one_shot", oneShot)
		if err := httpServer.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	select {
	case err := <-serveErr:
		return err
	case <-oneShotDone:
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	return errors.Join(httpServer.Shutdown(shutdownCtx), <-serveErr)
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func boolEnv(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

func newLogger(format string) *slog.Logger {
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	if format == "json" {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}
