package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"

	"github.com/xy200303/runbox/internal/config"
)

// serve keeps the request context alive while in-flight handlers drain.
// Serve returns as soon as Shutdown closes the listener, so the goroutine
// that owns the runner must also wait for Shutdown itself.
func serve(ctx context.Context, srv *http.Server, listener net.Listener, cfg config.Config, log *slog.Logger) error {
	requests, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()
	srv.BaseContext = func(net.Listener) context.Context { return requests }

	done := make(chan error, 1)
	go func() {
		if cfg.TLSCert != "" {
			done <- srv.ServeTLS(listener, cfg.TLSCert, cfg.TLSKey)
		} else {
			done <- srv.Serve(listener)
		}
	}()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		log.Info("shutdown requested")
	}

	deadline, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(deadline); err != nil {
		log.Warn("graceful shutdown timed out; cancelling in-flight requests", "error", err)
		cancelRequests()
		_ = srv.Close()
	}
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
