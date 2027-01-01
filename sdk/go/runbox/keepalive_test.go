package runbox

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDefaultClientHasNoOverallTimeout(t *testing.T) {
	c, err := NewClient(ClientOptions{BaseURL: "http://127.0.0.1:1", Token: "business"})
	if err != nil {
		t.Fatal(err)
	}
	if c.http.Timeout != 0 {
		t.Fatalf("default client timeout = %v; long calls must be bounded by context only", c.http.Timeout)
	}
}

func keepAliveServer(t *testing.T, body string) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "\n\n")
		w.(http.Flusher).Flush()
		time.Sleep(50 * time.Millisecond)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(ClientOptions{BaseURL: srv.URL, Token: "business", Identity: NewIdentity("alice")})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRunDecodesKeepAliveResult(t *testing.T) {
	c := keepAliveServer(t, `{"exit_code":3,"stdout":"ok","files":[],"queue_ms":0}`)
	res, err := c.Run(context.Background(), ExecRequest{Command: "true"})
	if err != nil || res.ExitCode != 3 || res.Stdout != "ok" {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
}

func TestRunReturnsLateFailureEnvelope(t *testing.T) {
	c := keepAliveServer(t, `{"error":{"code":"timeout","message":"command timed out"},"status":409}`)
	_, err := c.Run(context.Background(), ExecRequest{Command: "sleep 9"})
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusConflict || apiErr.Code != "timeout" {
		t.Fatalf("err = %#v", err)
	}
}

func TestStreamSkipsHeartbeats(t *testing.T) {
	c := keepAliveServer(t, `{"type":"heartbeat"}
{"type":"stdout","data":"hi"}
{"type":"heartbeat"}
{"type":"exit","result":{"exit_code":0,"stdout":"","files":[],"queue_ms":0}}
`)
	var seen []string
	res, err := c.Stream(context.Background(), Command{Command: "echo hi"}, func(e Event) error {
		seen = append(seen, e.Type)
		return nil
	})
	if err != nil || res == nil {
		t.Fatalf("res = %v, err = %v", res, err)
	}
	if len(seen) != 1 || seen[0] != "stdout" {
		t.Fatalf("events passed to callback = %v", seen)
	}
}
