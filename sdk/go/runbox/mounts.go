package runbox

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Mount projects a managed group directory into every workspace of the group.
// Children exposes only its immediate subdirectories, leaving siblings writable.
type Mount struct {
	Source   string `json:"source"`
	Target   string `json:"target"`
	Mode     string `json:"mode"`
	ReadOnly bool   `json:"readonly"`
	Disabled bool   `json:"disabled,omitempty"`
}

type MountList struct {
	Mounts []Mount `json:"mounts"`
}

const (
	MountDirectory = "directory"
	MountChildren  = "children"
)

// GroupAdmin scopes control-plane requests. Group names never select a host path.
type GroupAdmin struct {
	client *Client
	name   string
}
type SharedDirectory struct{ group GroupAdmin }

func (a *AdminClient) Group(name string) GroupAdmin { return GroupAdmin{a.transport, name} }
func (g GroupAdmin) Shared() SharedDirectory        { return SharedDirectory{g} }

func (g GroupAdmin) request(ctx context.Context, method, endpoint string, in, out any) error {
	if !ValidNamespace(g.name) {
		return BadRequest("invalid group name")
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	return g.client.doJSON(ctx, method, "/admin/v1/groups/"+g.name+endpoint, body, out)
}

func (g GroupAdmin) ListMounts(ctx context.Context) ([]Mount, error) {
	var result MountList
	err := g.request(ctx, http.MethodGet, "/mounts", nil, &result)
	return result.Mounts, err
}

// EnsureMount creates or replaces a read-only rule keyed by its workspace target.
func (g GroupAdmin) EnsureMount(ctx context.Context, m Mount) error {
	m.ReadOnly = true
	return g.request(ctx, http.MethodPut, "/mounts", m, nil)
}
func (g GroupAdmin) DeleteMount(ctx context.Context, target string) error {
	return g.request(ctx, http.MethodDelete, "/mounts?target="+url.QueryEscape(target), nil, nil)
}
func (s SharedDirectory) List(ctx context.Context, dir string, offset int) (DirectoryPage, error) {
	var out DirectoryPage
	err := s.group.request(ctx, http.MethodGet, "/shared?path="+url.QueryEscape(dir)+"&offset="+strconv.Itoa(offset), nil, &out)
	return out, err
}

// Manage returns an outcome for each selected entry, including partial failures.
func (s SharedDirectory) Manage(ctx context.Context, op FileOperation) ([]FileOutcome, error) {
	var out FileResults
	err := s.group.request(ctx, http.MethodPost, "/shared", op, &out)
	return out.Results, err
}
func (s SharedDirectory) single(ctx context.Context, action, name, dst string) error {
	result, err := s.Manage(ctx, FileOperation{Action: action, Paths: []string{name}, Destination: dst})
	if err != nil {
		return err
	}
	if len(result) != 1 {
		return Internal("invalid shared file result")
	}
	if result[0].Error != "" {
		return Conflict(result[0].Error, "shared file operation failed")
	}
	return nil
}
func (s SharedDirectory) EnsureDir(ctx context.Context, name string) error {
	return s.single(ctx, "ensure_dir", name, "")
}
func (s SharedDirectory) Mkdir(ctx context.Context, name string) error {
	return s.single(ctx, "mkdir", name, "")
}
func (s SharedDirectory) Extract(ctx context.Context, zip, dst string) error {
	return s.single(ctx, "extract", zip, dst)
}
func (s SharedDirectory) Remove(ctx context.Context, name string) error {
	return s.single(ctx, "delete", name, "")
}

func (s SharedDirectory) stream(ctx context.Context, method, name string, body io.Reader) (io.ReadCloser, error) {
	g := s.group
	if !ValidNamespace(g.name) {
		return nil, BadRequest("invalid group name")
	}
	endpoint := "/admin/v1/groups/" + g.name + "/shared/file?path=" + url.QueryEscape(name)
	req, err := g.client.newRequest(ctx, method, endpoint, body, "application/octet-stream")
	if err != nil {
		return nil, err
	}
	res, err := g.client.send(req)
	if err != nil {
		return nil, err
	}
	return res.Body, nil
}
func (s SharedDirectory) Upload(ctx context.Context, name string, src io.Reader) error {
	body, err := s.stream(ctx, http.MethodPut, name, src)
	if err != nil {
		return err
	}
	return body.Close()
}
func (s SharedDirectory) Download(ctx context.Context, name string) (io.ReadCloser, error) {
	return s.stream(ctx, http.MethodGet, name, nil)
}
func (s SharedDirectory) WriteText(ctx context.Context, name, text string) error {
	return s.Upload(ctx, name, strings.NewReader(text))
}
func (s SharedDirectory) ReadText(ctx context.Context, name string) (string, error) {
	body, err := s.Download(ctx, name)
	if err != nil {
		return "", err
	}
	defer body.Close()
	data, err := io.ReadAll(body)
	return string(data), err
}
