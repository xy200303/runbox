package bootstrap

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/shared/config"
)

func TestServeShutdown(t *testing.T) {
	for _, tc := range []struct {
		name    string
		timeout time.Duration
		force   bool
	}{
		{"drain", 5 * time.Second, false},
		{"cancel", 100 * time.Millisecond, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			started, draining, finish := make(chan struct{}), make(chan struct{}), make(chan struct{})
			canceled := make(chan bool, 1)
			srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(started)
				select {
				case <-finish:
					w.WriteHeader(http.StatusNoContent)
					canceled <- false
				case <-r.Context().Done():
					canceled <- true
				}
			})}
			srv.RegisterOnShutdown(func() { close(draining) })
			cfg := config.Defaults()
			cfg.ShutdownTimeout = tc.timeout
			done := make(chan error, 1)
			go func() { done <- Serve(ctx, srv, listener, cfg, slog.Default()) }()
			status := make(chan int, 1)
			go func() {
				client := &http.Client{Timeout: 8 * time.Second}
				response, err := client.Get("http://" + listener.Addr().String())
				if err != nil {
					status <- 0
					return
				}
				response.Body.Close()
				status <- response.StatusCode
			}()
			deadline := time.After(10 * time.Second)
			select {
			case <-started:
			case <-deadline:
				t.Fatal("request did not start")
			}
			stop()
			select {
			case <-draining:
			case <-deadline:
				t.Fatal("shutdown did not start")
			}
			if !tc.force {
				close(finish)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-deadline:
				t.Fatal("shutdown did not complete")
			}
			select {
			case got := <-canceled:
				if got != tc.force {
					t.Fatalf("handler canceled = %v, want %v", got, tc.force)
				}
			case <-deadline:
				t.Fatal("handler did not finish")
			}
			if code := <-status; !tc.force && code != http.StatusNoContent {
				t.Fatalf("request returned %d", code)
			}
		})
	}
}
