// Command runbox-exec runs inside a sandbox container and serves execution
// requests exclusively over a root-owned 0700 Unix domain socket (with an
// optional --dial stdin/stdout bridge for Docker Desktop vsock streams).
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
	"strings"
	"syscall"
	"time"

	"github.com/xy200303/runbox/internal/executor/bootstrap"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/protocol"
)

var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	check := flag.Bool("check", false, "validate executor configuration and exit")
	ping := flag.Bool("ping", false, "probe the running executor Unix domain socket and exit")
	dialPath := flag.String("dial", "", "dial an existing Unix domain socket and bridge stdin/stdout")
	socketPath := flag.String("socket", envOr("RUNBOX_EXEC_SOCKET", "/run/runbox-sock/exec.sock"), "Unix domain socket path")
	rootDir := flag.String("root", envOr("RUNBOX_ROOT", "/workspace"), "workspace mount root")
	tenantMode := flag.String("tenant-mode", envOr("RUNBOX_TENANT_MODE", protocol.TenantMulti), "multi or single")
	subject := flag.String("subject", os.Getenv("RUNBOX_EXEC_SUBJECT"), "bound identity hash in single-tenant mode")
	containerID := flag.String("container-id", os.Getenv("RUNBOX_CONTAINER_ID"), "container identifier")
	oneShot := flag.Bool("one-shot", boolEnv("RUNBOX_ONE_SHOT"), "exit after completing the first workspace request")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}
	if *ping {
		if err := pingExecutorSocket(*socketPath); err != nil {
			fmt.Fprintln(os.Stderr, "runbox-exec ping:", err)
			os.Exit(1)
		}
		return
	}
	if target := strings.TrimSpace(*dialPath); target != "" {
		if err := bootstrap.DialAndBridge(target, os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "runbox-exec dial:", err)
			os.Exit(1)
		}
		return
	}

	cfg := config.Defaults()
	if version != "dev" {
		cfg.Version = version
	}
	cfg.Root = *rootDir
	if boolEnv("RUNBOX_ALLOW_MISSING_CAPS") {
		cfg.AllowMissingCapabilities = true
	}
	if v := strings.TrimSpace(os.Getenv("RUNBOX_PIP_INDEX")); v != "" {
		cfg.PipIndex = v
	}
	if v := strings.TrimSpace(os.Getenv("RUNBOX_NPM_REGISTRY")); v != "" {
		cfg.NpmRegistry = v
	}
	if strings.TrimSpace(*socketPath) == "" {
		fmt.Fprintln(os.Stderr, "runbox-exec: socket path is required")
		os.Exit(2)
	}
	if *tenantMode != protocol.TenantMulti && *tenantMode != protocol.TenantSingle {
		fmt.Fprintln(os.Stderr, "runbox-exec: tenant-mode must be multi or single")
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
	if err := bootstrap.Serve(ctx, bootstrap.Options{
		Config:      cfg,
		SocketPath:  *socketPath,
		TenantMode:  *tenantMode,
		Subject:     strings.TrimSpace(*subject),
		ContainerID: *containerID,
		OneShot:     *oneShot,
		Logger:      logger,
	}); err != nil {
		logger.Error("runbox-exec stopped", "error", err)
		os.Exit(1)
	}
	logger.Info("runbox-exec stopped")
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

func pingExecutorSocket(sock string) error {
	target := strings.TrimSpace(sock)
	if target == "" {
		return errors.New("socket path is empty")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", target)
			},
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://exec/health", nil)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}
