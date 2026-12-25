package bootstrap

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/executor/service"
	"github.com/xy200303/runbox/internal/shared/config"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func TestServeExecutorOneShotLifecycle(t *testing.T) {
	var b [6]byte
	_, _ = rand.Read(b[:])
	sock := filepath.Join(os.TempDir(), "rbmain-"+hex.EncodeToString(b[:])+".sock")
	defer os.Remove(sock)

	cfg := config.Defaults()
	cfg.Root = t.TempDir()
	cfg.AllowMissingCapabilities = true
	cfg.ShutdownTimeout = 3 * time.Second

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- Serve(ctx, Options{
			Config:      cfg,
			SocketPath:  sock,
			TenantMode:  service.TenantSingle,
			ContainerID: "ctr_oneshot",
			OneShot:     true,
			Logger:      slog.Default(),
		})
	}()

	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sock)
			},
		},
		Timeout: 5 * time.Second,
	}

	ready := false
	for range 50 {
		resp, e := client.Get("http://unix/ready")
		if e == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !ready {
		t.Fatal("runbox-exec did not become ready over unix socket")
	}

	sub, _ := sandbox.NewIdentity("alice").CanonicalKey()
	req, _ := http.NewRequest(http.MethodPut, "http://unix/v1/text?path=done.txt", bytes.NewBufferString("ok\n"))
	req.Header.Set("X-Runbox-Exec-Subject", sub)
	req.Header.Set("X-Runbox-Exec-UID", "20005")
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("PUT /v1/text: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", resp.StatusCode)
	}

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Serve returned error: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("expected one-shot Serve to exit cleanly after single operation")
	}
}

func TestDialAndBridgeStreamOverUDS(t *testing.T) {
	var b [6]byte
	_, _ = rand.Read(b[:])
	sock := filepath.Join(os.TempDir(), "rbdial-"+hex.EncodeToString(b[:])+".sock")
	defer os.Remove(sock)

	cfg := config.Defaults()
	cfg.Root = t.TempDir()
	cfg.AllowMissingCapabilities = true
	cfg.ShutdownTimeout = 3 * time.Second

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- Serve(ctx, Options{
			Config:      cfg,
			SocketPath:  sock,
			TenantMode:  service.TenantMulti,
			ContainerID: "ctr_bridge",
			Logger:      slog.Default(),
		})
	}()

	for range 50 {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	bridgeTransport := &http.Transport{
		DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
			clientSide, bridgeSide := net.Pipe()
			go func() {
				defer bridgeSide.Close()
				_ = DialAndBridge(sock, bridgeSide, bridgeSide)
			}()
			return clientSide, nil
		},
	}
	defer bridgeTransport.CloseIdleConnections()

	client := &http.Client{Transport: bridgeTransport, Timeout: 5 * time.Second}
	sub, _ := sandbox.NewIdentity("bob").CanonicalKey()

	putReq, _ := http.NewRequest(http.MethodPut, "http://unix/v1/text?path=bridged.txt", bytes.NewBufferString("hello-vsock\n"))
	putReq.Header.Set("X-Runbox-Exec-Subject", sub)
	putReq.Header.Set("X-Runbox-Exec-UID", "20006")
	putReq.Header.Set("Content-Type", "text/plain; charset=utf-8")
	resp, err := client.Do(putReq)
	if err != nil {
		t.Fatalf("PUT via DialAndBridge: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", resp.StatusCode)
	}

	getReq, _ := http.NewRequest(http.MethodGet, "http://unix/v1/text?path=bridged.txt", nil)
	getReq.Header.Set("X-Runbox-Exec-Subject", sub)
	getReq.Header.Set("X-Runbox-Exec-UID", "20006")
	resp, err = client.Do(getReq)
	if err != nil {
		t.Fatalf("GET via DialAndBridge Keep-Alive: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("hello-vsock")) {
		t.Fatalf("unexpected bridged response: status=%d body=%q", resp.StatusCode, string(body))
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("Serve stop: %v", err)
	}
}
