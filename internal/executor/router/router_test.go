package router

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

	"github.com/xy200303/runbox/internal/executor/service"
	"github.com/xy200303/runbox/internal/shared/config"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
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
	containerID := "ctr_ephemeral_1"
	cfg := config.Defaults()
	cfg.Root = t.TempDir()
	cfg.AllowMissingCapabilities = true

	r, err := service.Open(cfg.Runner, service.Options{TenantMode: service.TenantSingle}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	doneCh := make(chan struct{}, 1)
	handler := New(cfg, r, Options{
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
	httpSrv := &http.Server{Handler: handler}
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

	resp, err := udsClient.Get("http://unix/ready")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("ready probe failed: resp=%v err=%v", resp, err)
	}
	resp.Body.Close()

	stateReq, _ := http.NewRequest(http.MethodGet, "http://unix/internal/v1/state", nil)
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

	sub, _ := sandbox.ScopedIdentity("acme", "alice").CanonicalKey()
	putReq, _ := http.NewRequest(http.MethodPut, "http://unix/v1/text?path=greeting.txt", bytes.NewBufferString("hello-uds\n"))
	putReq.Header.Set("X-Runbox-Exec-Subject", sub)
	putReq.Header.Set("X-Runbox-Exec-Namespace", "acme")
	putReq.Header.Set("X-Runbox-Exec-UID", "20010")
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

	getReq, _ := http.NewRequest(http.MethodGet, "http://unix/v1/text?path=greeting.txt", nil)
	getReq.Header.Set("X-Runbox-Exec-Subject", sub)
	getReq.Header.Set("X-Runbox-Exec-Namespace", "acme")
	getReq.Header.Set("X-Runbox-Exec-UID", "20010")
	resp, err = udsClient.Do(getReq)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 on second one-shot operation, got %d", resp.StatusCode)
	}
}
