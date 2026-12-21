package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/runner"
	"github.com/xy200303/runbox/internal/server"
)

// run owns the service resources. Shutdown drains requests and stops the
// workspace sweeper before the identity database is closed.
func run(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	r, err := runner.New(cfg.Runner, logger)
	if err != nil {
		return fmt.Errorf("initialize runner: %w", err)
	}
	defer r.Close()

	listener, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	app := server.New(cfg, r, logger)
	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// Large uploads and downloads can legitimately run longer than a
		// command. Put slow-client protection in the reverse proxy instead of
		// imposing a fixed body timeout here.
		ReadTimeout:    0,
		WriteTimeout:   0,
		IdleTimeout:    2 * time.Minute,
		MaxHeaderBytes: 1 << 20,
	}

	sweepCtx, stopSweep := context.WithCancel(ctx)
	sweepDone := make(chan struct{})
	go func() {
		defer close(sweepDone)
		sweepLoop(sweepCtx, r, cfg.SweepInterval, logger)
	}()
	logger.Info("runboxd starting",
		"version", cfg.Version,
		"addr", listener.Addr().String(),
		"root", cfg.Root,
		"max_concurrency", cfg.MaxConcurrency,
		"tls", cfg.TLSCert != "",
	)

	err = serve(ctx, httpServer, listener, cfg, logger)
	stopSweep()
	<-sweepDone
	return err
}

func sweepLoop(ctx context.Context, r *runner.Runner, interval time.Duration, logger *slog.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			swept, err := r.Sweep(ctx)
			if err != nil && !errors.Is(err, context.Canceled) {
				logger.Warn("workspace sweep failed", "error", err)
				continue
			}
			if swept > 0 {
				logger.Info("workspace sweep finished", "removed", swept)
			}
		}
	}
}
