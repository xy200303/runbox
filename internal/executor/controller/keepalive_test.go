package controller

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/shared/httpx"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func shortenKeepAlive(t *testing.T) {
	t.Helper()
	prevCommit, prevInterval := commitDelay, keepAliveInterval
	commitDelay, keepAliveInterval = 50*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { commitDelay, keepAliveInterval = prevCommit, prevInterval })
}

// strictClient fails any request whose response headers take longer than 200ms,
// like callers that configure http.Transport.ResponseHeaderTimeout.
func strictClient() *http.Client {
	return &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 200 * time.Millisecond}}
}

func failJSON(c *gin.Context, err error) { httpx.Fail(c, nil, err) }

func longServer(t *testing.T, work time.Duration, result any, err error) *httptest.Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.POST("/", func(c *gin.Context) {
		long := startLongResponse(c)
		time.Sleep(work)
		long.finish(http.StatusOK, result, err, failJSON)
	})
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	return srv
}

func TestLongResponseOutlivesResponseHeaderTimeout(t *testing.T) {
	shortenKeepAlive(t)
	srv := longServer(t, 600*time.Millisecond, sandbox.Result{ExitCode: 7}, nil)

	resp, err := strictClient().Post(srv.URL, "application/json", nil)
	if err != nil {
		t.Fatalf("long request was cut off: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if !strings.HasPrefix(string(body), "\n") {
		t.Fatalf("expected keep-alive newlines before the result, got %q", body)
	}
	var result sandbox.Result
	if err := json.Unmarshal(body, &result); err != nil || result.ExitCode != 7 {
		t.Fatalf("result = %+v, err = %v, body = %q", result, err, body)
	}
}

func TestLongResponseReportsLateFailureInEnvelope(t *testing.T) {
	shortenKeepAlive(t)
	srv := longServer(t, 300*time.Millisecond, nil, sandbox.Conflict("timeout", "command timed out"))

	resp, err := strictClient().Post(srv.URL, "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var envelope struct {
		Error  sandbox.Error `json:"error"`
		Status int           `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || envelope.Status != http.StatusConflict || envelope.Error.Code != "timeout" {
		t.Fatalf("status = %d, envelope = %+v", resp.StatusCode, envelope)
	}
}

func TestLongResponseKeepsStatusForQuickFailure(t *testing.T) {
	shortenKeepAlive(t)
	srv := longServer(t, 0, nil, sandbox.NewError(http.StatusTooManyRequests, "busy", "busy"))

	resp, err := strictClient().Post(srv.URL, "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", resp.StatusCode)
	}
}

func TestEventStreamSendsHeadersAndHeartbeatsWhileQuiet(t *testing.T) {
	shortenKeepAlive(t)
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.POST("/", func(c *gin.Context) {
		stream := openEventStream(c, func() {})
		defer stream.close()
		time.Sleep(500 * time.Millisecond)
		stream.finish(sandbox.Event{Type: "exit", Result: &sandbox.Result{}})
	})
	srv := httptest.NewServer(engine)
	defer srv.Close()

	resp, err := strictClient().Post(srv.URL, "application/json", nil)
	if err != nil {
		t.Fatalf("quiet stream was cut off: %v", err)
	}
	defer resp.Body.Close()
	var types []string
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		var event sandbox.Event
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			t.Fatal(err)
		}
		types = append(types, event.Type)
	}
	if len(types) < 2 || types[0] != sandbox.EventHeartbeat || types[len(types)-1] != "exit" {
		t.Fatalf("events = %v, want heartbeats followed by exit", types)
	}
}

func TestEventStreamSendsNoHeartbeatAfterTerminalEvent(t *testing.T) {
	shortenKeepAlive(t)
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.POST("/", func(c *gin.Context) {
		stream := openEventStream(c, func() {})
		defer stream.close()
		stream.finish(sandbox.Event{Type: "exit", Result: &sandbox.Result{}})
		// Stay open across several heartbeat intervals. Closing immediately
		// would hide a heartbeat that raced with the terminal event.
		time.Sleep(4 * keepAliveInterval)
	})
	srv := httptest.NewServer(engine)
	defer srv.Close()

	resp, err := strictClient().Post(srv.URL, "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var types []string
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		var event sandbox.Event
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			t.Fatal(err)
		}
		types = append(types, event.Type)
	}
	if len(types) != 1 || types[0] != "exit" {
		t.Fatalf("events = %v, want only exit", types)
	}
}
