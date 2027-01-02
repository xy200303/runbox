package runbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/xy200303/runbox/sdk/go/internal/wire"
)

// ClientOptions configures a Runbox HTTP client.
type ClientOptions struct {
	// Cluster forces Worker routing without discovery. By default the SDK detects it automatically.
	Cluster bool
	// DisableDirect keeps data requests on the Server, e.g. when Workers are unreachable from the client.
	DisableDirect    bool
	AllowHTTPCluster bool
	BaseURL          string
	Token            string
	// Group selects a business group container pool (optional; defaults to the token's bound group or "default").
	Group string
	// Identity can be omitted for Health/Capabilities, or overridden per call via WithIdentity.
	Identity   Identity
	Isolation  string
	Stateless  bool
	HTTPClient *http.Client
}

// Client communicates with a Runbox host daemon over HTTP, WebSocket, and MCP.
type Client struct {
	routes    *routeCache
	baseURL   string
	token     string
	group     string
	identity  Identity
	isolation string
	stateless bool
	http      *http.Client
}

var _ Backend = (*Client)(nil)

// NewClient validates options and constructs a concurrency-safe Runbox client.
func NewClient(opts ClientOptions) (*Client, error) {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		return nil, BadRequest("base URL is required")
	}
	parsed, err := url.Parse(base)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, BadRequest("base URL must be an absolute http(s) URL")
	}
	group := strings.TrimSpace(opts.Group)
	if group != "" && !ValidNamespace(group) {
		return nil, BadRequest("invalid group")
	}
	isolation := strings.TrimSpace(opts.Isolation)
	if isolation != "" && !ValidIsolation(isolation) {
		return nil, BadRequest("isolation must be shared, dedicated or ephemeral")
	}
	if opts.Stateless {
		if isolation != "" && isolation != IsolationEphemeral {
			return nil, BadRequest("stateless mode requires ephemeral isolation")
		}
		isolation = IsolationEphemeral
	}
	var routes *routeCache
	eligible := (parsed.Scheme == "https" || opts.AllowHTTPCluster) && parsed.Hostname() != "" &&
		base == parsed.Scheme+"://"+parsed.Host && strings.TrimSpace(opts.Token) != ""
	if opts.Cluster && opts.DisableDirect {
		return nil, BadRequest("Cluster and DisableDirect are mutually exclusive")
	}
	if opts.Cluster && !eligible {
		return nil, BadRequest("cluster requires an HTTPS controller origin and token")
	}
	if eligible && !opts.DisableDirect {
		routes = &routeCache{entries: make(map[string]*routeEntry), allowHTTP: opts.AllowHTTPCluster, forced: opts.Cluster}
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		// No client-wide timeout: commands, streams and transfers may run for a
		// long time. Bound each call with its context instead.
		httpClient = &http.Client{}
	}
	transport := *httpClient
	transport.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{
		routes:    routes,
		baseURL:   base,
		token:     opts.Token,
		group:     group,
		identity:  opts.Identity,
		isolation: isolation,
		stateless: opts.Stateless,
		http:      &transport,
	}, nil
}

func (c *Client) Enabled() bool { return c != nil && c.baseURL != "" }

// WithIdentity returns a shallow copy bound to another identity, sharing the underlying connection pool.
func (c *Client) WithIdentity(identity Identity) *Client {
	copied := *c
	copied.identity = identity
	return &copied
}

// WithGroup returns a shallow copy targeting the named business group, sharing the underlying connection pool.
func (c *Client) WithGroup(group string) *Client {
	copied := *c
	copied.group = strings.TrimSpace(group)
	return &copied
}

func (c *Client) effectiveIdentity() Identity {
	id := c.identity
	if id.Group == "" && c.group != "" {
		id.Group = c.group
	}
	return id
}

// WithIsolation returns a shallow copy selecting a container tier ("shared", "dedicated", or "ephemeral").
func (c *Client) WithIsolation(mode string) *Client {
	copied := *c
	copied.isolation = strings.TrimSpace(mode)
	if copied.isolation != IsolationEphemeral {
		copied.stateless = false
	}
	return &copied
}

// WithStatelessEphemeral returns a shallow copy dispatching calls to one-shot pre-warmed ephemeral containers.
func (c *Client) WithStatelessEphemeral() *Client {
	copied := *c
	copied.isolation = IsolationEphemeral
	copied.stateless = true
	return &copied
}

func (c *Client) scoped(identity Identity) (*Client, error) {
	if identity == (Identity{}) {
		identity = c.identity
	}
	if err := identity.Validate(); err != nil {
		return nil, err
	}
	return c.WithIdentity(identity), nil
}

func (c *Client) requireIdentity() error {
	if err := c.identity.Validate(); err != nil {
		return err
	}
	return nil
}

func (c *Client) Health(ctx context.Context) (*Health, error) {
	var health Health
	if err := c.doJSON(ctx, http.MethodGet, "/health", nil, &health); err != nil {
		return nil, err
	}
	return &health, nil
}

func (c *Client) Capabilities(ctx context.Context) (*Capabilities, error) {
	caps, err := c.fetchCapabilities(ctx)
	if err == nil && c.routes != nil && !c.routes.forced {
		c.routes.mu.Lock()
		c.routes.observeLocked(caps)
		c.routes.mu.Unlock()
	}
	return caps, err
}

func (c *Client) fetchCapabilities(ctx context.Context) (*Capabilities, error) {
	var caps Capabilities
	if err := c.doJSON(ctx, http.MethodGet, "/v1/capabilities", nil, &caps); err != nil {
		return nil, err
	}
	return &caps, nil
}

func (c *Client) IsReady(ctx context.Context) (bool, error) {
	request, err := c.newRequest(ctx, http.MethodGet, "/ready", nil, "")
	if err != nil {
		return false, err
	}
	response, err := c.doRaw(request)
	if err != nil {
		return false, err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	switch response.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusServiceUnavailable:
		return false, nil
	default:
		return false, NewError(response.StatusCode, fmt.Sprintf("http_%d", response.StatusCode), http.StatusText(response.StatusCode))
	}
}

func (c *Client) WaitReady(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		interval = 250 * time.Millisecond
	}
	for {
		ready, err := c.IsReady(ctx)
		if err == nil && ready {
			return nil
		}
		select {
		case <-ctx.Done():
			if err != nil {
				return NewError(0, "not_ready", ctx.Err().Error()+": "+err.Error())
			}
			return NewError(0, "not_ready", ctx.Err().Error())
		case <-time.After(interval):
		}
	}
}

func (c *Client) Metrics(ctx context.Context) (string, error) {
	request, err := c.newRequest(ctx, http.MethodGet, "/metrics", nil, "")
	if err != nil {
		return "", err
	}
	request.Header.Set("Accept", "text/plain")
	response, err := c.send(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return "", Internal(err.Error())
	}
	return string(body), nil
}

func toFileParts(files []FileUpload) ([]wire.FilePart, error) {
	parts := make([]wire.FilePart, len(files))
	for i, f := range files {
		if _, err := NormalizeRel(f.Path); err != nil {
			return nil, err
		}
		if f.Reader == nil {
			return nil, BadRequest("missing upload reader")
		}
		parts[i] = wire.FilePart{Path: f.Path, Reader: f.Reader}
	}
	return parts, nil
}

// Run executes a command for the client's bound identity, streaming any attached files directly.
func (c *Client) Run(ctx context.Context, req ExecRequest) (*Result, error) {
	if err := c.requireIdentity(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.Command) == "" {
		return nil, BadRequest("command is required")
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	// The server enforces the command timeout and keeps the response alive; the
	// caller's context is the only client-side limit.
	execCtx := ctx

	var response *http.Response
	if len(req.Files) == 0 {
		payload := Command{
			Command:         req.Command,
			TimeoutSeconds:  wire.SecondsCeil(timeout),
			SkipOutputs:     req.SkipOutputs,
			Secrets:         req.Secrets,
			MaxOutputLines:  req.MaxOutputLines,
			MaxOutputTokens: req.MaxOutputTokens,
			OutputLog:       req.OutputLog,
		}
		body, err := json.Marshal(payload)
		if err != nil {
			return nil, Internal(err.Error())
		}
		request, err := c.newRequest(execCtx, http.MethodPost, "/v1/exec", bytes.NewReader(body), "application/json")
		if err != nil {
			return nil, err
		}
		response, err = c.send(request)
		if err != nil {
			return nil, err
		}
	} else {
		parts, err := toFileParts(req.Files)
		if err != nil {
			return nil, err
		}
		pr, pw := io.Pipe()
		writer := multipart.NewWriter(pw)
		go func() {
			defer pw.Close()
			if err := writer.WriteField("command", req.Command); err != nil {
				pw.CloseWithError(err)
				return
			}
			if err := writer.WriteField("timeout_seconds", strconv.Itoa(wire.SecondsCeil(timeout))); err != nil {
				pw.CloseWithError(err)
				return
			}
			if req.SkipOutputs {
				if err := writer.WriteField("skip_outputs", "true"); err != nil {
					pw.CloseWithError(err)
					return
				}
			}
			if req.MaxOutputLines != 0 {
				if err := writer.WriteField("max_output_lines", strconv.Itoa(req.MaxOutputLines)); err != nil {
					pw.CloseWithError(err)
					return
				}
			}
			if req.MaxOutputTokens != 0 {
				if err := writer.WriteField("max_output_tokens", strconv.Itoa(req.MaxOutputTokens)); err != nil {
					pw.CloseWithError(err)
					return
				}
			}
			if req.OutputLog != "" {
				if err := writer.WriteField("output_log", req.OutputLog); err != nil {
					pw.CloseWithError(err)
					return
				}
			}
			if len(req.Secrets) > 0 {
				secBytes, mErr := json.Marshal(req.Secrets)
				if mErr != nil {
					pw.CloseWithError(mErr)
					return
				}
				if err := writer.WriteField("secrets", string(secBytes)); err != nil {
					pw.CloseWithError(err)
					return
				}
			}
			if err := wire.WriteMultipartFiles(writer, parts); err != nil {
				pw.CloseWithError(err)
				return
			}
			if err := writer.Close(); err != nil {
				pw.CloseWithError(err)
			}
		}()
		request, err := c.newRequest(execCtx, http.MethodPost, "/v1/exec", pr, writer.FormDataContentType())
		if err != nil {
			pr.Close()
			return nil, err
		}
		response, err = c.send(request)
		if err != nil {
			return nil, err
		}
	}
	defer response.Body.Close()
	var result Result
	if err := decodeJSON(response, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *Client) Exec(ctx context.Context, identity Identity, command string, timeout time.Duration) (*Result, error) {
	client, err := c.scoped(identity)
	if err != nil {
		return nil, err
	}
	return client.Run(ctx, ExecRequest{Command: command, Timeout: timeout})
}

func (c *Client) SaveFile(ctx context.Context, identity Identity, name string, reader io.Reader, size int64) (string, error) {
	client, err := c.scoped(identity)
	if err != nil {
		return "", err
	}
	uploaded, err := client.Upload(ctx, name, reader, size)
	if err != nil {
		return "", err
	}
	return uploaded.Path, nil
}

func (c *Client) Upload(ctx context.Context, remotePath string, reader io.Reader, size int64) (*UploadedFile, error) {
	if err := c.requireIdentity(); err != nil {
		return nil, err
	}
	if _, err := NormalizeRel(remotePath); err != nil {
		return nil, err
	}
	if reader == nil {
		return nil, BadRequest("missing file body")
	}
	req, err := c.newRequest(ctx, http.MethodPut, "/v1/path?path="+url.QueryEscape(remotePath), struct{ io.Reader }{reader}, "application/octet-stream")
	if err != nil {
		return nil, err
	}
	if size > 0 {
		req.ContentLength = size
	}
	response, err := c.send(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var uploaded UploadedFile
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&uploaded); err != nil {
		return nil, Internal("invalid upload response: " + err.Error())
	}
	return &uploaded, nil
}

func (c *Client) UploadBytes(ctx context.Context, name string, data []byte) (*UploadedFile, error) {
	return c.Upload(ctx, name, bytes.NewReader(data), int64(len(data)))
}

func (c *Client) UploadFile(ctx context.Context, remotePath, localPath string) (*UploadedFile, error) {
	file, err := os.Open(localPath)
	if err != nil {
		return nil, BadRequest(err.Error())
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, BadRequest(err.Error())
	}
	return c.Upload(ctx, remotePath, file, info.Size())
}

func (c *Client) UploadBatch(ctx context.Context, files []FileUpload) ([]UploadedFile, error) {
	if err := c.requireIdentity(); err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, BadRequest("at least one file is required")
	}
	parts, err := toFileParts(files)
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	writer := multipart.NewWriter(pw)
	go func() {
		defer pw.Close()
		if err := wire.WriteMultipartFiles(writer, parts); err != nil {
			pw.CloseWithError(err)
			return
		}
		if err := writer.Close(); err != nil {
			pw.CloseWithError(err)
		}
	}()
	request, err := c.newRequest(ctx, http.MethodPost, "/v1/files/batch", pr, writer.FormDataContentType())
	if err != nil {
		pr.Close()
		return nil, err
	}
	response, err := c.send(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	var payload struct {
		Files []UploadedFile `json:"files"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&payload); err != nil {
		return nil, Internal("invalid batch upload response: " + err.Error())
	}
	return payload.Files, nil
}

func (c *Client) OpenPath(ctx context.Context, identity Identity, path string) (io.ReadCloser, string, error) {
	reader, meta, err := c.OpenPathWithOptions(ctx, identity, path, PathOptions{})
	if err != nil {
		return nil, "", err
	}
	return reader, meta.Name, nil
}

func (c *Client) OpenPathWithOptions(ctx context.Context, identity Identity, path string, opts PathOptions) (io.ReadCloser, PathMeta, error) {
	client, err := c.scoped(identity)
	if err != nil {
		return nil, PathMeta{}, err
	}
	if _, err := NormalizeRel(path); err != nil {
		return nil, PathMeta{}, err
	}
	request, err := client.newRequest(ctx, http.MethodGet, "/v1/path?path="+url.QueryEscape(path), nil, "")
	if err != nil {
		return nil, PathMeta{}, err
	}
	if opts.Range != "" {
		request.Header.Set("Range", opts.Range)
	}
	response, err := client.send(request)
	if err != nil {
		return nil, PathMeta{}, err
	}
	return response.Body, PathMeta{
		Name:        wire.ResponseFilename(response),
		Size:        response.ContentLength,
		ContentType: response.Header.Get("Content-Type"),
	}, nil
}

func (c *Client) DownloadPathTo(ctx context.Context, identity Identity, path string, w io.Writer) (string, int64, error) {
	reader, name, err := c.OpenPath(ctx, identity, path)
	if err != nil {
		return "", 0, err
	}
	defer reader.Close()
	n, err := io.Copy(w, reader)
	return name, n, err
}

func (c *Client) ReadPath(ctx context.Context, identity Identity, path string) ([]byte, error) {
	reader, _, err := c.OpenPath(ctx, identity, path)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, Internal(err.Error())
	}
	return data, nil
}

func (c *Client) DownloadToFile(ctx context.Context, identity Identity, path, destination string) (int64, error) {
	file, err := os.Create(destination)
	if err != nil {
		return 0, BadRequest(err.Error())
	}
	_, written, err := c.DownloadPathTo(ctx, identity, path, file)
	if err != nil {
		file.Close()
		return written, err
	}
	if err := file.Close(); err != nil {
		return written, Internal(err.Error())
	}
	return written, nil
}

func (c *Client) OpenArchive(ctx context.Context, identity Identity, paths []string) (io.ReadCloser, error) {
	client, err := c.scoped(identity)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, BadRequest("at least one path is required")
	}
	query := url.Values{}
	for _, p := range paths {
		query.Add("path", p)
	}
	request, err := client.newRequest(ctx, http.MethodGet, "/v1/archive?"+query.Encode(), nil, "")
	if err != nil {
		return nil, err
	}
	response, err := client.send(request)
	if err != nil {
		return nil, err
	}
	return response.Body, nil
}

func (c *Client) DownloadArchive(ctx context.Context, identity Identity, paths []string, w io.Writer) (int64, error) {
	reader, err := c.OpenArchive(ctx, identity, paths)
	if err != nil {
		return 0, err
	}
	defer reader.Close()
	return io.Copy(w, reader)
}

func (c *Client) List(ctx context.Context, identity Identity, path string) ([]ListEntry, error) {
	client, err := c.scoped(identity)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Entries []ListEntry `json:"entries"`
	}
	endpoint := "/v1/list"
	if path != "" {
		endpoint += "?path=" + url.QueryEscape(path)
	}
	if err := client.doJSON(ctx, http.MethodGet, endpoint, nil, &payload); err != nil {
		return nil, err
	}
	return payload.Entries, nil
}

func (c *Client) DeleteWorkspace(ctx context.Context, identity Identity) error {
	client, err := c.scoped(identity)
	if err != nil {
		return err
	}
	request, err := client.newRequest(ctx, http.MethodDelete, "/v1/workspace", nil, "")
	if err != nil {
		return err
	}
	response, err := client.send(request)
	if err != nil {
		return err
	}
	response.Body.Close()
	return nil
}

// CreateTransfer issues a single-use bearer transfer credential for /v1/path.
func (c *Client) CreateTransfer(ctx context.Context, request TransferRequest) (*Transfer, error) {
	return c.transfer(ctx, request, false)
}

// Presign issues a single-use HMAC-signed PUT or GET URL for direct browser file transfers.
func (c *Client) Presign(ctx context.Context, request TransferRequest) (string, error) {
	result, err := c.transfer(ctx, request, true)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(result.URL, "/v1/path?") && !c.routes.enabled() {
		return c.baseURL + result.URL, nil
	}
	if !strings.HasPrefix(result.URL, "https://") {
		return "", errors.New("missing or invalid Runbox presigned URL")
	}
	return result.URL, nil
}

func (c *Client) transfer(ctx context.Context, request TransferRequest, presign bool) (*Transfer, error) {
	if err := c.requireIdentity(); err != nil {
		return nil, err
	}
	if _, err := NormalizeRel(request.Path); err != nil {
		return nil, err
	}
	data, err := json.Marshal(struct {
		TransferRequest
		Presign bool `json:"presign,omitempty"`
	}{request, presign})
	if err != nil {
		return nil, err
	}
	var out Transfer
	if err := c.doJSON(ctx, http.MethodPost, "/v1/transfers", bytes.NewReader(data), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) doJSON(ctx context.Context, method, endpoint string, body io.Reader, out any) error {
	contentType := ""
	if body != nil {
		contentType = "application/json"
	}
	request, err := c.newRequest(ctx, method, endpoint, body, contentType)
	if err != nil {
		return err
	}
	response, err := c.send(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if out == nil {
		return nil
	}
	return decodeJSON(response, out)
}

// decodeJSON reads a success body. Long requests may commit 200 before they
// finish and then report a failure as {"error":{...},"status":N}.
func decodeJSON(response *http.Response, out any) error {
	body, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return NewError(0, "unreachable", err.Error())
	}
	var envelope struct {
		Error  json.RawMessage `json:"error"`
		Status int             `json:"status"`
	}
	if json.Unmarshal(body, &envelope) == nil && envelope.Status > 0 && bytes.HasPrefix(bytes.TrimSpace(envelope.Error), []byte("{")) {
		var failure Error
		if json.Unmarshal(envelope.Error, &failure) == nil {
			failure.Status = envelope.Status
			return &failure
		}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return Internal("invalid runner response: " + err.Error())
	}
	return nil
}

func (c *Client) newRequest(ctx context.Context, method, endpoint string, body io.Reader, contentType string) (*http.Request, error) {
	base, token := c.baseURL, c.token
	var direct bool
	if isSandboxPath(endpoint) {
		var err error
		direct, err = c.useWorker(ctx)
		if err != nil {
			return nil, err
		}
	}
	if direct {
		route, err := c.resolveRoute(ctx)
		if err != nil {
			return nil, err
		}
		base, token = route.Endpoint, route.AccessToken
		if !route.OneShot && !route.Stateless && c.isolation != IsolationEphemeral && !c.stateless {
			ctx = context.WithValue(ctx, workerRequest{}, endpoint)
		}
	}
	request, err := http.NewRequestWithContext(ctx, method, base+endpoint, body)
	if err != nil {
		return nil, Internal(err.Error())
	}
	request.Header.Set("User-Agent", "runbox-go/"+Version)
	request.Header.Set("Accept", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if !direct {
		eff := c.effectiveIdentity()
		if eff.ID != "" || eff.Namespace != "" {
			if err := eff.Validate(); err != nil {
				return nil, err
			}
			request.Header.Set("X-Runbox-Identity", eff.ID)
			if eff.Namespace != "" {
				request.Header.Set("X-Runbox-Namespace", eff.Namespace)
			}
		}
		if eff.Group != "" {
			if !ValidNamespace(eff.Group) {
				return nil, BadRequest("invalid group")
			}
			request.Header.Set("X-Runbox-Group", eff.Group)
		}
	}
	if !direct && isSandboxPath(endpoint) {
		if c.isolation != "" && !ValidIsolation(c.isolation) {
			return nil, BadRequest("isolation must be shared, dedicated or ephemeral")
		}
		if c.isolation != "" {
			request.Header.Set("X-Runbox-Isolation", c.isolation)
		}
		if c.stateless {
			request.Header.Set("X-Runbox-Stateless", "true")
		}
	}
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}
	return request, nil
}

func (c *Client) doRaw(request *http.Request) (*http.Response, error) {
	response, err := c.http.Do(request)
	if err != nil {
		if request.Context().Err() != nil {
			return nil, NewError(0, "canceled", request.Context().Err().Error())
		}
		return nil, NewError(0, "unreachable", err.Error())
	}
	return response, nil
}

func (c *Client) send(request *http.Request) (*http.Response, error) {
	var response *http.Response
	var err error
	if endpoint, ok := request.Context().Value(workerRequest{}).(string); ok && isSandboxPath(endpoint) && request.Header.Get("X-Runbox-Identity") == "" {
		response, err = c.sendWorker(request, endpoint)
	} else {
		response, err = c.doRaw(request)
	}
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		defer response.Body.Close()
		return nil, decodeAPIError(response)
	}
	return response, nil
}

func decodeAPIError(response *http.Response) error {
	var payload Error
	body, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	_ = json.Unmarshal(body, &payload)
	message := strings.TrimSpace(payload.Message)
	if message == "" {
		message = strings.TrimSpace(string(body))
	}
	if message == "" || len(message) > 2048 || strings.HasPrefix(message, "<") {
		message = http.StatusText(response.StatusCode)
	}
	code := payload.Code
	if code == "" {
		code = fmt.Sprintf("http_%d", response.StatusCode)
	}
	payload.Status, payload.Code, payload.Message = response.StatusCode, code, message
	return &payload
}
