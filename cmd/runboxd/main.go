// Command runboxd serves the Runbox host daemon across Linux, macOS, and Windows.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/xy200303/runbox/internal/daemon/bootstrap"
	"github.com/xy200303/runbox/internal/shared/config"
)

// version is injected at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	check := flag.Bool("check", false, "validate configuration and exit")
	envFile := flag.String("env-file", os.Getenv("RUNBOX_ENV_FILE"), "optional path to runboxd.env configuration file")
	logFile := flag.String("log-file", os.Getenv("RUNBOX_LOG_FILE"), "optional log file path (used by launchd / Windows Service)")
	role := flag.String("role", "", "server or worker")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}

	if strings.TrimSpace(*envFile) != "" {
		if err := config.LoadEnvFileIntoProcess(*envFile); err != nil {
			fmt.Fprintln(os.Stderr, "runboxd: load env-file:", err)
			os.Exit(2)
		}
	}

	roleVal := strings.TrimSpace(*role)
	if roleVal == "" {
		roleVal = os.Getenv("RUNBOX_ROLE")
	}
	cfg, err := config.FromEnv(func(name string) string {
		if name == "RUNBOX_ROLE" {
			return roleVal
		}
		return os.Getenv(name)
	})
	os.Unsetenv("RUNBOX_JOIN_TOKEN")
	if err != nil {
		fmt.Fprintln(os.Stderr, "runboxd:", err)
		if strings.TrimSpace(*envFile) == "" {
			if _, sErr := os.Stat("/etc/runbox/runboxd.env"); sErr == nil {
				fmt.Fprintln(os.Stderr, "hint: manage the host service via 'sudo runbox start|status|logs', or pass '--env-file /etc/runbox/runboxd.env'")
			}
		}
		os.Exit(2)
	}
	if version != "dev" {
		cfg.Version = version
	}
	if *check {
		fmt.Printf("configuration ok (version=%s, role=%s, addr=%s, root=%s)\n", cfg.Version, cfg.Role, cfg.Addr, cfg.Root)
		return
	}

	logWriter := io.Writer(os.Stdout)
	var openedLog *os.File
	if lf := strings.TrimSpace(*logFile); lf != "" {
		if err := os.MkdirAll(filepath.Dir(lf), 0o755); err == nil {
			if st, sErr := os.Stat(lf); sErr == nil && st.Size() > 32<<20 {
				_ = os.Rename(lf, lf+".1")
			}
			if f, oErr := os.OpenFile(lf, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640); oErr == nil {
				openedLog = f
				logWriter = f
			}
		}
	}
	if openedLog != nil {
		defer openedLog.Close()
	}

	logger := newLoggerWithWriter(cfg.LogFormat, logWriter)
	slog.SetDefault(logger)
	if cfg.AllowAnonymous {
		logger.Warn("authentication is disabled (RUNBOX_ALLOW_ANONYMOUS=1); do not expose this runner")
	}

	handled, svcErr := maybeRunAsPlatformService(func(svcCtx context.Context) error {
		return bootstrap.Run(svcCtx, cfg, logger)
	})
	if handled {
		if svcErr != nil {
			logger.Error("runboxd service stopped", "error", svcErr)
			os.Exit(1)
		}
		logger.Info("runboxd service stopped")
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := bootstrap.Run(ctx, cfg, logger); err != nil {
		logger.Error("runboxd stopped", "error", err)
		os.Exit(1)
	}
	logger.Info("runboxd stopped")
}

func newLoggerWithWriter(format string, out io.Writer) *slog.Logger {
	options := &slog.HandlerOptions{Level: slog.LevelInfo}
	if format == "json" {
		return slog.New(slog.NewJSONHandler(out, options))
	}
	return slog.New(slog.NewTextHandler(out, options))
}
