package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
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

func shortSocketPath(t *testing.T) string {
	t.Helper()
	var b [6]byte
	_, _ = rand.Read(b[:])
	p := filepath.Join(os.TempDir(), "rbexec-"+hex.EncodeToString(b[:])+".sock")
	t.Cleanup(func() { _ = os.Remove(p) })
	return p
}

func TestExecutorServerOverUDSAndOneShot(t *testing.T) {
	signer, err := execauth.Generate()
	if err != nil {
		t.Fatal(err)
	}
	containerID := "ctr_ephemeral_1"
	verifier, err := execauth.NewVerifier(signer.PublicKeyHex(), containerID, runner.TenantSingle)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Root = t.TempDir()
	cfg.AllowMissingCapabilities = true

	r, err := runner.OpenStateless(cfg.Runner, runner.StatelessConfig{TenantMode: runner.TenantSingle}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	doneCh := make(chan struct{}, 1)
	srv := NewExecutor(cfg, r, ExecutorOptions{
		Verifier:      verifier,
		ContainerID:   containerID,
		OneShot:       true,
		OnOneShotDone: func() { doneCh <- struct{}{} },
	}, nil)

	sock := shortSocketPath(t)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	httpSrv := &http.Server{Handler: srv.Handler()}
	go func() { _ = httpSrv.Serve(ln) }()
	defer httpSrv.Close()

	udsClient := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sock)
			},
		},
		Timeout: 15 * time.Second,
	}
	defer udsClient.CloseIdleConnections()

	// Health and internal state probes must NOT consume the one-shot slot.
	resp, err := udsClient.Get("http://unix/ready")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("ready probe failed: resp=%v err=%v", resp, err)
	}
	resp.Body.Close()

	ctrlTok, err := signer.MintControl(containerID, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	stateReq, _ := http.NewRequest(http.MethodGet, "http://unix/internal/v1/state", nil)
	stateReq.Header.Set("Authorization", "Bearer "+ctrlTok)
	resp, err = udsClient.Do(stateReq)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("internal state failed: resp=%v err=%v", resp, err)
	}
	var st sandbox.ExecutorState
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !st.OneShot || st.Consumed {
		t.Fatalf("expected unconsumed one-shot state, got %+v", st)
	}

	// Mint tenant execution token and write text over UDS.
	sub, _ := sandbox.ScopedIdentity("acme", "alice").CanonicalKey()
	execTok, err := signer.Mint(execauth.Claims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: sub},
		ContainerID:      containerID,
		TenantMode:       runner.TenantSingle,
		Namespace:        "acme",
		UID:              20010,
		OneShot:          true,
		Permissions:      []string{auth.Read, auth.Write, auth.Execute},
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	putReq, _ := http.NewRequest(http.MethodPut, "http://unix/v1/text?path=greeting.txt", bytes.NewBufferString("hello-uds\n"))
	putReq.Header.Set("Authorization", "Bearer "+execTok)
	putReq.Header.Set("Content-Type", "text/plain; charset=utf-8")
	resp, err = udsClient.Do(putReq)
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("first one-shot request failed: status=%v err=%v", resp, err)
	}
	resp.Body.Close()

	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected OnOneShotDone callback after first operation")
	}

	// A second workspace operation on the same one-shot executor must be rejected with 409.
	getReq, _ := http.NewRequest(http.MethodGet, "http://unix/v1/text?path=greeting.txt", nil)
	getReq.Header.Set("Authorization", "Bearer "+execTok)
	resp, err = udsClient.Do(getReq)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on second one-shot operation, got %d", resp.StatusCode)
	}
}
