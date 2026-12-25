package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/execauth"
	"github.com/xy200303/runbox/internal/runner"
	"github.com/xy200303/runbox/sdk/go"
)

func TestServeExecutorOneShotLifecycle(t *testing.T) {
	signer, err := execauth.Generate()
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := execauth.NewVerifier(signer.PublicKeyHex(), "ctr_oneshot", runner.TenantSingle)
	if err != nil {
		t.Fatal(err)
	}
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
		errCh <- serveExecutor(ctx, cfg, sock, runner.StatelessConfig{TenantMode: runner.TenantSingle}, verifier, "ctr_oneshot", true, newLogger("text"))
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
	tok, err := signer.Mint(execauth.Claims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: sub},
		ContainerID:      "ctr_oneshot",
		TenantMode:       runner.TenantSingle,
		UID:              20005,
		OneShot:          true,
		Permissions:      []string{auth.Read, auth.Write, auth.Execute},
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	req, _ := http.NewRequest(http.MethodPut, "http://unix/v1/text?path=done.txt", bytes.NewBufferString("ok\n"))
	req.Header.Set("Authorization", "Bearer "+tok)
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
			t.Fatalf("serveExecutor returned error: %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("expected one-shot serveExecutor to exit cleanly after single operation")
	}
}
