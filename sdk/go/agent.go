package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func requestJSON[T any](ctx context.Context, c *Client, method, path string, in any) (T, error) {
	var out T
	if err := c.requireIdentity(); err != nil {
		return out, err
	}
	if in == nil {
		err := c.doJSON(ctx, method, path, nil, &out)
		return out, err
	}
	body, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	err = c.doJSON(ctx, method, path, bytes.NewReader(body), &out)
	return out, err
}

func (c *Client) ReadText(ctx context.Context, path string, q TextRange) (TextPage, error) {
	values := url.Values{"path": {path}}
	for k, v := range map[string]int{"start_line": q.StartLine, "end_line": q.EndLine, "offset": q.Offset, "max_bytes": q.MaxBytes} {
		if v != 0 {
			values.Set(k, strconv.Itoa(v))
		}
	}
	return requestJSON[TextPage](ctx, c, "GET", "/v1/text?"+values.Encode(), nil)
}

func (c *Client) WriteText(ctx context.Context, path, text string) error {
	if err := c.requireIdentity(); err != nil {
		return err
	}
	req, err := c.newRequest(ctx, "PUT", "/v1/text?path="+url.QueryEscape(path), strings.NewReader(text), "text/plain; charset=utf-8")
	if err != nil {
		return err
	}
	resp, err := c.send(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(new(json.RawMessage))
}

func (c *Client) EditText(ctx context.Context, path string, edits []Edit) error {
	_, err := requestJSON[json.RawMessage](ctx, c, "PATCH", "/v1/text?path="+url.QueryEscape(path), map[string]any{"edits": edits})
	return err
}
func (c *Client) ApplyPatch(ctx context.Context, p PatchRequest) (PatchResult, error) {
	return requestJSON[PatchResult](ctx, c, "POST", "/v1/patch", p)
}
func (c *Client) StartJob(ctx context.Context, cmd Command) (Job, error) {
	return requestJSON[Job](ctx, c, "POST", "/v1/jobs", cmd)
}
func (c *Client) Jobs(ctx context.Context) ([]Job, error) {
	result, err := requestJSON[struct {
		Jobs []Job `json:"jobs"`
	}](ctx, c, "GET", "/v1/jobs", nil)
	return result.Jobs, err
}
func (c *Client) Job(ctx context.Context, id string) (Job, error) {
	return requestJSON[Job](ctx, c, "GET", "/v1/jobs/"+url.PathEscape(id), nil)
}
func (c *Client) StopJob(ctx context.Context, id string) (Job, error) {
	return requestJSON[Job](ctx, c, "DELETE", "/v1/jobs/"+url.PathEscape(id), nil)
}
func (c *Client) JobOutput(ctx context.Context, id string, offset int64, limit, waitMS int) (JobOutput, error) {
	path := fmt.Sprintf("/v1/jobs/%s/output?offset=%d&limit=%d&wait_ms=%d", url.PathEscape(id), offset, limit, waitMS)
	return requestJSON[JobOutput](ctx, c, "GET", path, nil)
}

// Stream calls receive for stdout and stderr. Returning an error stops the command.
func (c *Client) Stream(ctx context.Context, cmd Command, receive func(Event) error) (*Result, error) {
	if err := c.requireIdentity(); err != nil {
		return nil, err
	}
	b, err := json.Marshal(cmd)
	if err != nil {
		return nil, err
	}
	req, err := c.newRequest(ctx, "POST", "/v1/exec/stream", bytes.NewReader(b), "application/json")
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/x-ndjson")
	resp, err := c.send(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	for {
		var e Event
		if err := dec.Decode(&e); err != nil {
			return nil, err
		}
		if e.Error != nil {
			return nil, e.Error
		}
		if e.Type == "exit" {
			return e.Result, nil
		}
		if receive != nil {
			if err := receive(e); err != nil {
				return nil, err
			}
		}
	}
}

type Terminal struct{ conn *websocket.Conn }

// OpenTerminal waits for the PTY to be ready. Close it after use.
func (c *Client) OpenTerminal(ctx context.Context, start Event) (*Terminal, error) {
	if err := c.requireIdentity(); err != nil {
		return nil, err
	}
	req, err := c.newRequest(ctx, "GET", "/v1/terminal", nil, "")
	if err != nil {
		return nil, err
	}
	conn, _, err := websocket.Dial(ctx, req.URL.String(), &websocket.DialOptions{HTTPClient: c.http, HTTPHeader: req.Header})
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(1 << 20)
	t := &Terminal{conn}
	start.Type = "start"
	if err = t.Send(ctx, start); err == nil {
		var ready Event
		ready, err = t.Receive(ctx)
		if err == nil && ready.Type != "ready" {
			err = Internal("expected terminal ready")
		}
	}
	if err != nil {
		conn.CloseNow()
		return nil, err
	}
	return t, nil
}

func (t *Terminal) Send(ctx context.Context, event Event) error {
	return wsjson.Write(ctx, t.conn, event)
}
func (t *Terminal) Receive(ctx context.Context) (Event, error) {
	var event Event
	err := wsjson.Read(ctx, t.conn, &event)
	if event.Error != nil {
		return event, event.Error
	}
	return event, err
}
func (t *Terminal) Close() error { return t.conn.CloseNow() }

type authenticatedTransport struct {
	base    http.RoundTripper
	headers http.Header
}

func (t authenticatedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	copy := req.Clone(req.Context())
	for k, v := range t.headers {
		if k != "Accept" {
			copy.Header[k] = v
		}
	}
	return t.base.RoundTrip(copy)
}

// ConnectMCP opens an official MCP session scoped to this client's identity.
func (c *Client) ConnectMCP(ctx context.Context) (*mcp.ClientSession, error) {
	if err := c.requireIdentity(); err != nil {
		return nil, err
	}
	req, err := c.newRequest(ctx, "POST", "/mcp", nil, "")
	if err != nil {
		return nil, err
	}
	hc := *c.http
	if hc.Transport == nil {
		hc.Transport = http.DefaultTransport
	}
	hc.Transport = authenticatedTransport{base: hc.Transport, headers: req.Header}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client := mcp.NewClient(&mcp.Implementation{Name: "runbox-go", Version: Version}, nil)
	return client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: req.URL.String(), HTTPClient: &hc, DisableStandaloneSSE: true}, nil)
}
