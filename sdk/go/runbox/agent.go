package runbox

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/xy200303/runbox/sdk/go/internal/wire"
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

// Stateful interpreter sessions

func (c *Client) CreateSession(ctx context.Context, opts SessionOptions) (Session, error) {
	return requestJSON[Session](ctx, c, http.MethodPost, "/v1/sessions", opts)
}

func (c *Client) Sessions(ctx context.Context) ([]Session, error) {
	out, err := requestJSON[struct {
		Sessions []Session `json:"sessions"`
	}](ctx, c, http.MethodGet, "/v1/sessions", nil)
	return out.Sessions, err
}

func sessionRequest[T any](ctx context.Context, c *Client, method, id, suffix string, in any) (T, error) {
	if _, err := hex.DecodeString(id); len(id) != 32 || err != nil {
		var zero T
		return zero, BadRequest("invalid session ID")
	}
	return requestJSON[T](ctx, c, method, "/v1/sessions/"+id+suffix, in)
}

func (c *Client) Session(ctx context.Context, id string) (Session, error) {
	return sessionRequest[Session](ctx, c, http.MethodGet, id, "", nil)
}

func (c *Client) ExecSession(ctx context.Context, id string, code SessionCode) (Result, error) {
	return sessionRequest[Result](ctx, c, http.MethodPost, id, "/exec", code)
}

func (c *Client) CloseSession(ctx context.Context, id string) (Session, error) {
	return sessionRequest[Session](ctx, c, http.MethodDelete, id, "", nil)
}

// Structured text, edits & Git patches

func (c *Client) ReadText(ctx context.Context, path string, q TextRange) (TextPage, error) {
	values := url.Values{"path": {path}}
	for k, v := range map[string]int{
		"start_line": q.StartLine,
		"end_line":   q.EndLine,
		"offset":     q.Offset,
		"max_lines":  q.MaxLines,
		"max_tokens": q.MaxTokens,
	} {
		if v != 0 {
			values.Set(k, strconv.Itoa(v))
		}
	}
	return requestJSON[TextPage](ctx, c, http.MethodGet, "/v1/text?"+values.Encode(), nil)
}

func (c *Client) WriteText(ctx context.Context, path, text string) error {
	if err := c.requireIdentity(); err != nil {
		return err
	}
	req, err := c.newRequest(ctx, http.MethodPut, "/v1/text?path="+url.QueryEscape(path), strings.NewReader(text), "text/plain; charset=utf-8")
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
	_, err := requestJSON[json.RawMessage](ctx, c, http.MethodPatch, "/v1/text?path="+url.QueryEscape(path), map[string]any{"edits": edits})
	return err
}

func (c *Client) ApplyPatch(ctx context.Context, p PatchRequest) (PatchResult, error) {
	return requestJSON[PatchResult](ctx, c, http.MethodPost, "/v1/patch", p)
}

// Detached background jobs

func (c *Client) StartJob(ctx context.Context, cmd Command) (Job, error) {
	return requestJSON[Job](ctx, c, http.MethodPost, "/v1/jobs", cmd)
}

func (c *Client) Jobs(ctx context.Context) ([]Job, error) {
	result, err := requestJSON[struct {
		Jobs []Job `json:"jobs"`
	}](ctx, c, http.MethodGet, "/v1/jobs", nil)
	return result.Jobs, err
}

func (c *Client) Job(ctx context.Context, id string) (Job, error) {
	return requestJSON[Job](ctx, c, http.MethodGet, "/v1/jobs/"+url.PathEscape(id), nil)
}

func (c *Client) StopJob(ctx context.Context, id string) (Job, error) {
	return requestJSON[Job](ctx, c, http.MethodDelete, "/v1/jobs/"+url.PathEscape(id), nil)
}

func (c *Client) JobOutput(ctx context.Context, id string, offset int64, limit, waitMS int) (JobOutput, error) {
	path := fmt.Sprintf("/v1/jobs/%s/output?offset=%d&limit=%d&wait_ms=%d", url.PathEscape(id), offset, limit, waitMS)
	return requestJSON[JobOutput](ctx, c, http.MethodGet, path, nil)
}

// NDJSON command streaming, WebSocket PTY terminal & official MCP client

func (c *Client) Stream(ctx context.Context, cmd Command, receive func(Event) error) (*Result, error) {
	if err := c.requireIdentity(); err != nil {
		return nil, err
	}
	b, err := json.Marshal(cmd)
	if err != nil {
		return nil, err
	}
	req, err := c.newRequest(ctx, http.MethodPost, "/v1/exec/stream", bytes.NewReader(b), "application/json")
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
		if e.Type == EventHeartbeat {
			continue
		}
		if receive != nil {
			if err := receive(e); err != nil {
				return nil, err
			}
		}
	}
}

type Terminal struct{ conn *websocket.Conn }

func (c *Client) OpenTerminal(ctx context.Context, start Event) (*Terminal, error) {
	if err := c.requireIdentity(); err != nil {
		return nil, err
	}
	req, err := c.newRequest(ctx, http.MethodGet, "/v1/terminal", nil, "")
	if err != nil {
		return nil, err
	}
	conn, _, err := websocket.Dial(ctx, req.URL.String(), &websocket.DialOptions{
		HTTPClient: c.http,
		HTTPHeader: req.Header,
	})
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

func (c *Client) ConnectMCP(ctx context.Context) (*mcp.ClientSession, error) {
	if err := c.requireIdentity(); err != nil {
		return nil, err
	}
	req, err := c.newRequest(ctx, http.MethodPost, "/mcp", nil, "")
	if err != nil {
		return nil, err
	}
	hc := *c.http
	if hc.Transport == nil {
		hc.Transport = http.DefaultTransport
	}
	hc.Transport = wire.AuthenticatedTransport{Base: hc.Transport, Headers: req.Header}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client := mcp.NewClient(&mcp.Implementation{Name: "runbox-go", Version: Version}, nil)
	return client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             req.URL.String(),
		HTTPClient:           &hc,
		DisableStandaloneSSE: true,
	}, nil)
}
