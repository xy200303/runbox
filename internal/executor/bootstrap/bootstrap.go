// Package bootstrap manages the Unix socket lifecycle and vsock stdio bridge for runbox-exec.
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/xy200303/runbox/internal/executor/proc"
	"github.com/xy200303/runbox/internal/executor/router"
	"github.com/xy200303/runbox/internal/executor/service"
	"github.com/xy200303/runbox/internal/shared/config"
)

type Options struct {
	Config      config.Config
	SocketPath  string
	TenantMode  string
	Subject     string
	ContainerID string
	OneShot     bool
	Logger      *slog.Logger
}

// DialAndBridge connects stdin/stdout directly to an existing container Unix domain socket.
func DialAndBridge(socketPath string, in io.Reader, out io.Writer) error {
	conn, err := net.DialTimeout("unix", socketPath, 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	uconn, _ := conn.(*net.UnixConn)
	inDone := make(chan error, 1)
	go func() {
		_, copyErr := io.Copy(conn, in)
		if uconn != nil {
			_ = uconn.CloseWrite()
		}
		inDone <- copyErr
	}()
	_, outErr := io.Copy(out, conn)
	_ = conn.Close()
	inErr := <-inDone
	if outErr != nil && !errors.Is(outErr, net.ErrClosed) {
		return outErr
	}
	if inErr != nil && !errors.Is(inErr, net.ErrClosed) {
		return inErr
	}
	return nil
}

// Serve binds the 0700 Unix domain socket and runs the stateless container executor until shutdown.
func Serve(ctx context.Context, opts Options) error {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	proc.HardenContainerStartup(os.Getenv("RUNBOX_NETWORK_MODE"), opts.TenantMode, logger)
	svc, err := service.Open(opts.Config.Runner, service.Options{
		TenantMode: opts.TenantMode,
		Subject:    opts.Subject,
	}, logger)
	if err != nil {
		return fmt.Errorf("initialize stateless executor: %w", err)
	}
	defer svc.Close()

	parent := filepath.Dir(opts.SocketPath)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return fmt.Errorf("prepare socket directory: %w", err)
	}
	_ = os.Remove(opts.SocketPath)
	listener, err := net.Listen("unix", opts.SocketPath)
	if err != nil {
		return fmt.Errorf("listen unix socket: %w", err)
	}
	defer func() {
		_ = listener.Close()
		_ = os.Remove(opts.SocketPath)
	}()
	if runtime.GOOS != "windows" {
		if err := os.Chmod(opts.SocketPath, 0600); err != nil {
			return fmt.Errorf("chmod unix socket: %w", err)
		}
	}

	oneShotDone := make(chan struct{}, 1)
	handler := router.New(opts.Config, svc, router.Options{
		ContainerID: opts.ContainerID,
		OneShot:     opts.OneShot,
		OnOneShotDone: func() {
			select {
			case oneShotDone <- struct{}{}:
			default:
			}
		},
	}, logger)

	// The host proxy closes idle connections after 30 seconds. A longer server
	// idle timeout prevents the executor from closing a connection the proxy is
	// about to reuse, which would fail a request that cannot be replayed.
	httpServer := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       5 * time.Minute,
	}

	serveErr := make(chan error, 1)
	go func() {
		logger.Info("runbox-exec listening", "socket", opts.SocketPath, "tenant_mode", opts.TenantMode, "one_shot", opts.OneShot)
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
		// The host reads the final execution delta over the control socket
		// before removing a one-shot sandbox. Business routes are already
		// sealed by oneShotGuard. Bound the lifetime if the host disappears.
		select {
		case <-ctx.Done():
		case <-time.After(1500 * time.Millisecond):
		}
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), opts.Config.ShutdownTimeout)
	defer cancel()
	return errors.Join(httpServer.Shutdown(shutdownCtx), <-serveErr)
}
