// Command runboxd serves the Runbox execution sandbox.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/xy200303/runbox/internal/config"
)

// version is injected at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	check := flag.Bool("check", false, "validate configuration and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "runboxd:", err)
		os.Exit(2)
	}
	if version != "dev" {
		cfg.Version = version
	}
	if *check {
		fmt.Printf("configuration ok (version=%s, addr=%s, root=%s)\n", cfg.Version, cfg.Addr, cfg.Root)
		return
	}

	logger := newLogger(cfg.LogFormat)
	slog.SetDefault(logger)
	if cfg.AllowAnonymous {
		logger.Warn("authentication is disabled (RUNBOX_ALLOW_ANONYMOUS=1); do not expose this runner")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, logger); err != nil {
		logger.Error("runboxd stopped", "error", err)
		os.Exit(1)
	}
	logger.Info("runboxd stopped")
}

func newLogger(format string) *slog.Logger {
	options := &slog.HandlerOptions{Level: slog.LevelInfo}
	if format == "json" {
		return slog.New(slog.NewJSONHandler(os.Stdout, options))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, options))
}
