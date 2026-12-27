package runbox

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// AdminClient manages business space tokens, runtime policies, workloads, and cluster nodes.
type AdminClient struct{ transport *Client }

type AdminClientOptions struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client
}

func NewAdminClient(opts AdminClientOptions) (*AdminClient, error) {
	if strings.TrimSpace(opts.Token) == "" {
		return nil, BadRequest("management token required")
	}
	transport, err := NewClient(ClientOptions{
		BaseURL:    opts.BaseURL,
		Token:      opts.Token,
		HTTPClient: opts.HTTPClient,
	})
	if err != nil {
		return nil, err
	}
	return &AdminClient{transport: transport}, nil
}

func (a *AdminClient) OpenAPI(ctx context.Context) (json.RawMessage, error) {
	var result json.RawMessage
	err := a.transport.doJSON(ctx, http.MethodGet, "/admin/v1/openapi.json", nil, &result)
	return result, err
}

// Groups, spaces & tokens

func (a *AdminClient) ListGroups(ctx context.Context) ([]GroupInfo, error) {
	var result struct {
		Groups []GroupInfo `json:"groups"`
	}
	err := a.transport.doJSON(ctx, http.MethodGet, "/admin/v1/groups", nil, &result)
	return result.Groups, err
}

func (a *AdminClient) GetGroup(ctx context.Context, name string) (GroupInfo, error) {
	var result GroupInfo
	if !ValidNamespace(name) {
		return result, BadRequest("invalid group name")
	}
	err := a.transport.doJSON(ctx, http.MethodGet, "/admin/v1/groups/"+url.PathEscape(name), nil, &result)
	return result, err
}

func (a *AdminClient) CreateGroup(ctx context.Context, spec GroupSpec) (GroupInfo, error) {
	var result GroupInfo
	if strings.TrimSpace(spec.Name) == "" {
		return result, BadRequest("group name is required")
	}
	data, err := json.Marshal(spec)
	if err != nil {
		return result, err
	}
	err = a.transport.doJSON(ctx, http.MethodPost, "/admin/v1/groups", bytes.NewReader(data), &result)
	return result, err
}

func (a *AdminClient) UpdateGroup(ctx context.Context, name string, patch GroupPatch) (GroupInfo, error) {
	var result GroupInfo
	if !ValidNamespace(name) {
		return result, BadRequest("invalid group name")
	}
	data, err := json.Marshal(patch)
	if err != nil {
		return result, err
	}
	err = a.transport.doJSON(ctx, http.MethodPatch, "/admin/v1/groups/"+url.PathEscape(name), bytes.NewReader(data), &result)
	return result, err
}

func (a *AdminClient) DeleteGroup(ctx context.Context, name string) error {
	if !ValidNamespace(name) {
		return BadRequest("invalid group name")
	}
	return a.transport.doJSON(ctx, http.MethodDelete, "/admin/v1/groups/"+url.PathEscape(name), nil, nil)
}

func (a *AdminClient) ListTokens(ctx context.Context) ([]TokenInfo, error) {
	var result struct {
		Tokens []TokenInfo `json:"tokens"`
	}
	err := a.transport.doJSON(ctx, http.MethodGet, "/admin/v1/tokens", nil, &result)
	return result.Tokens, err
}

func (a *AdminClient) CreateToken(ctx context.Context, grant TokenGrant) (IssuedToken, error) {
	var result IssuedToken
	data, err := json.Marshal(grant)
	if err != nil {
		return result, err
	}
	err = a.transport.doJSON(ctx, http.MethodPost, "/admin/v1/tokens", bytes.NewReader(data), &result)
	return result, err
}

func (a *AdminClient) CreateSpaceToken(ctx context.Context, spec SpaceSpec) (IssuedToken, error) {
	if strings.TrimSpace(spec.Name) == "" {
		return IssuedToken{}, BadRequest("space name is required")
	}
	return a.CreateToken(ctx, TokenGrant{SpaceSpec: spec})
}

func validTokenOrSpaceRef(id string) bool {
	return len(id) > 0 && ValidNamespace(id)
}

func (a *AdminClient) UpdateToken(ctx context.Context, idOrName string, patch TokenPatch) (TokenInfo, error) {
	var result TokenInfo
	if !validTokenOrSpaceRef(idOrName) {
		return result, BadRequest("invalid token id or group name")
	}
	data, err := json.Marshal(patch)
	if err != nil {
		return result, err
	}
	err = a.transport.doJSON(ctx, http.MethodPatch, "/admin/v1/tokens/"+url.PathEscape(idOrName), bytes.NewReader(data), &result)
	return result, err
}

func (a *AdminClient) UpdateSpaceToken(ctx context.Context, idOrName string, patch SpacePatch) (TokenInfo, error) {
	return a.UpdateToken(ctx, idOrName, TokenPatch{SpacePatch: patch})
}

func (a *AdminClient) RotateToken(ctx context.Context, idOrName string) (IssuedToken, error) {
	return a.RotateTokenWithGrace(ctx, idOrName, 0)
}

func (a *AdminClient) RotateTokenWithGrace(ctx context.Context, idOrName string, graceSeconds int) (IssuedToken, error) {
	var result IssuedToken
	if !validTokenOrSpaceRef(idOrName) {
		return result, BadRequest("invalid token id or space name")
	}
	var body *bytes.Reader
	if graceSeconds > 0 {
		raw, err := json.Marshal(RotateTokenOptions{GraceSeconds: graceSeconds})
		if err != nil {
			return result, err
		}
		body = bytes.NewReader(raw)
		err = a.transport.doJSON(ctx, http.MethodPost, "/admin/v1/tokens/"+url.PathEscape(idOrName)+"/rotate", body, &result)
		return result, err
	}
	err := a.transport.doJSON(ctx, http.MethodPost, "/admin/v1/tokens/"+url.PathEscape(idOrName)+"/rotate", nil, &result)
	return result, err
}

func (a *AdminClient) RevokeToken(ctx context.Context, idOrName string) error {
	if !validTokenOrSpaceRef(idOrName) {
		return BadRequest("invalid token id or space name")
	}
	return a.transport.doJSON(ctx, http.MethodDelete, "/admin/v1/tokens/"+url.PathEscape(idOrName), nil, nil)
}

func (a *AdminClient) ListAudit(ctx context.Context) ([]AuditEvent, error) {
	return a.ListAuditForGroup(ctx, nil)
}

func (a *AdminClient) ListAuditForGroup(ctx context.Context, group *string) ([]AuditEvent, error) {
	var result struct {
		Events []AuditEvent `json:"events"`
	}
	err := a.transport.doJSON(ctx, http.MethodGet, scopedGroupURL("/admin/v1/audit", group, nil), nil, &result)
	return result.Events, err
}

// Runtime settings & policies

func (a *AdminClient) PreviewCleanup(ctx context.Context, retentionSeconds int) (CleanupPreview, error) {
	var result CleanupPreview
	body, err := json.Marshal(map[string]int{"retention_seconds": retentionSeconds})
	if err != nil {
		return result, err
	}
	err = a.transport.doJSON(ctx, http.MethodPost, "/admin/v1/settings/preview", bytes.NewReader(body), &result)
	return result, err
}

func (a *AdminClient) GetSettings(ctx context.Context) (Settings, error) {
	var result Settings
	err := a.transport.doJSON(ctx, http.MethodGet, "/admin/v1/settings", nil, &result)
	return result, err
}

func (a *AdminClient) UpdateSettings(ctx context.Context, patch map[string]*int) (Settings, error) {
	var result Settings
	data, err := json.Marshal(patch)
	if err != nil {
		return result, err
	}
	err = a.transport.doJSON(ctx, http.MethodPatch, "/admin/v1/settings", bytes.NewReader(data), &result)
	return result, err
}

func (t PolicyTarget) path() (string, error) {
	const root = "/admin/v1/"
	switch {
	case t.IdentityHash != "" && t.Namespace == "" && ValidKey(t.IdentityHash):
		return root + "identities/" + t.IdentityHash + "/policy", nil
	case t.IdentityHash == "" && ValidNamespace(t.Namespace):
		return root + "namespaces/" + t.Namespace + "/policy", nil
	case t == (PolicyTarget{}):
		return root + "policies/default", nil
	default:
		return "", BadRequest("expected one valid policy target")
	}
}

func (a *AdminClient) GetPolicy(ctx context.Context, t PolicyTarget) (ResourcePolicy, error) {
	var out ResourcePolicy
	path, err := t.path()
	if err == nil {
		err = a.transport.doJSON(ctx, http.MethodGet, path, nil, &out)
	}
	return out, err
}

func (a *AdminClient) UpdatePolicy(ctx context.Context, t PolicyTarget, patch PolicyPatch) (ResourcePolicy, error) {
	var out ResourcePolicy
	path, err := t.path()
	if err != nil {
		return out, err
	}
	data, err := json.Marshal(patch)
	if err != nil {
		return out, err
	}
	err = a.transport.doJSON(ctx, http.MethodPatch, path, bytes.NewReader(data), &out)
	return out, err
}

// Workload monitoring & task cancellation

func scopedURL(path string, namespace *string) string {
	return scopedGroupURL(path, nil, namespace)
}

func scopedGroupURL(path string, group, namespace *string) string {
	q := url.Values{}
	if group != nil && *group != "" {
		q.Set("group", *group)
	}
	if namespace != nil {
		q.Set("namespace", *namespace)
	}
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

func (a *AdminClient) Overview(ctx context.Context, namespace *string) (Overview, error) {
	return a.OverviewForGroup(ctx, nil, namespace)
}

func (a *AdminClient) OverviewForGroup(ctx context.Context, group, namespace *string) (Overview, error) {
	var result Overview
	err := a.transport.doJSON(ctx, http.MethodGet, scopedGroupURL("/admin/v1/overview", group, namespace), nil, &result)
	return result, err
}

func (a *AdminClient) ListNamespaces(ctx context.Context) ([]NamespaceInfo, error) {
	return a.ListNamespacesForGroup(ctx, nil)
}

func (a *AdminClient) ListNamespacesForGroup(ctx context.Context, group *string) ([]NamespaceInfo, error) {
	var result struct {
		Partial    bool            `json:"partial"`
		Namespaces []NamespaceInfo `json:"namespaces"`
	}
	err := a.transport.doJSON(ctx, http.MethodGet, scopedGroupURL("/admin/v1/namespaces", group, nil), nil, &result)
	if err == nil && result.Partial {
		return nil, NewError(503, "partial_result", "one or more workers did not report")
	}
	return result.Namespaces, err
}

func monitorParams(group, namespace *string) url.Values {
	params := url.Values{}
	if group != nil && *group != "" {
		params.Set("group", *group)
	}
	if namespace != nil {
		params.Set("namespace", *namespace)
	}
	return params
}

type InsightsQuery struct {
	Group, Namespace *string
	Window           string
	UTCOffset        int
}

func (a *AdminClient) Insights(ctx context.Context, query InsightsQuery) (Insights, error) {
	params := monitorParams(query.Group, query.Namespace)
	if query.Window != "" {
		params.Set("window", query.Window)
	}
	if query.UTCOffset != 0 {
		params.Set("utc_offset", strconv.Itoa(query.UTCOffset))
	}
	var result Insights
	err := a.transport.doJSON(ctx, http.MethodGet, "/admin/v1/insights?"+params.Encode(), nil, &result)
	return result, err
}

type DirectoryQuery struct {
	Group, Namespace *string
	Path             string
	Offset           int
}

// BrowseWorkspace lists file metadata. Omit Path for the root, and pass
// the previous page's nonzero Next value as Offset to continue.
func (a *AdminClient) BrowseWorkspace(ctx context.Context, hash string, query DirectoryQuery) (DirectoryPage, error) {
	var result DirectoryPage
	if !ValidKey(hash) {
		return result, BadRequest("invalid workspace key")
	}
	params := monitorParams(query.Group, query.Namespace)
	if query.Path != "" {
		params.Set("path", query.Path)
	}
	if query.Offset != 0 {
		params.Set("offset", strconv.Itoa(query.Offset))
	}
	err := a.transport.doJSON(ctx, http.MethodGet, "/admin/v1/identities/"+hash+"/files?"+params.Encode(), nil, &result)
	return result, err
}

type WorkspaceText struct {
	Content string `json:"content"`
}

type WorkspaceTextQuery struct {
	Group, Namespace *string
	Path             string
}

func (q WorkspaceTextQuery) url(hash, resource string) (string, error) {
	if !ValidKey(hash) || q.Path == "" {
		return "", BadRequest("invalid workspace key or file path")
	}
	params := monitorParams(q.Group, q.Namespace)
	params.Set("path", q.Path)
	return "/admin/v1/identities/" + hash + "/" + resource + "?" + params.Encode(), nil
}

func (a *AdminClient) ReadWorkspaceText(ctx context.Context, hash string, q WorkspaceTextQuery) (string, error) {
	url, err := q.url(hash, "text")
	if err != nil {
		return "", err
	}
	var result WorkspaceText
	err = a.transport.doJSON(ctx, http.MethodGet, url, nil, &result)
	return result.Content, err
}

func (a *AdminClient) WriteWorkspaceText(ctx context.Context, hash string, q WorkspaceTextQuery, content string) error {
	url, err := q.url(hash, "text")
	if err != nil {
		return err
	}
	data, err := json.Marshal(WorkspaceText{Content: content})
	if err != nil {
		return err
	}
	return a.transport.doJSON(ctx, http.MethodPut, url, bytes.NewReader(data), nil)
}

// ManageWorkspaceFiles applies a selection from a single directory.
// Inspect each outcome, even when err is nil.
func (a *AdminClient) ManageWorkspaceFiles(ctx context.Context, hash string, op FileOperation) ([]FileOutcome, error) {
	if !ValidKey(hash) {
		return nil, BadRequest("invalid workspace key")
	}
	data, err := json.Marshal(op)
	if err != nil {
		return nil, err
	}
	var result FileResults
	err = a.transport.doJSON(ctx, http.MethodPost, "/admin/v1/identities/"+hash+"/files", bytes.NewReader(data), &result)
	return result.Results, err
}

// PresignWorkspaceFile grants a single GET or PUT without disclosing Admin credentials.
func (a *AdminClient) PresignWorkspaceFile(ctx context.Context, hash string, input WorkspaceTransferRequest) (string, error) {
	if !ValidKey(hash) || input.Path == "" || (input.Method != http.MethodGet && input.Method != http.MethodPut) {
		return "", BadRequest("invalid workspace transfer")
	}
	data, err := json.Marshal(input)
	if err != nil {
		return "", err
	}
	var result WorkspaceTransfer
	if err = a.transport.doJSON(ctx, http.MethodPost, "/admin/v1/identities/"+hash+"/transfers", bytes.NewReader(data), &result); err != nil {
		return "", err
	}
	if strings.HasPrefix(result.URL, "/admin/v1/path?") {
		return a.transport.baseURL + result.URL, nil
	}
	u, err := url.Parse(result.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "/v1/path" || u.RawQuery == "" || u.Fragment != "" {
		return "", BadRequest("invalid workspace transfer URL")
	}
	return result.URL, nil
}

func (a *AdminClient) workspaceStream(ctx context.Context, hash, method, path string, body io.Reader, size int64) (io.ReadCloser, error) {
	target, err := a.PresignWorkspaceFile(ctx, hash, WorkspaceTransferRequest{Method: method, Path: path})
	if err != nil {
		return nil, err
	}
	// Never forward the Admin token or expose signed URLs in transport errors.
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, BadRequest("invalid workspace transfer request")
	}
	if method == http.MethodPut {
		req.Header.Set("Content-Type", "application/octet-stream")
		if size > 0 {
			req.ContentLength = size
		}
	}
	response, err := a.transport.send(req)
	if err != nil {
		if e, ok := err.(*Error); ok && e.Code == "unreachable" {
			return nil, NewError(0, "unreachable", "workspace transfer failed")
		}
		return nil, err
	}
	return response.Body, nil
}

// UploadWorkspaceFile streams a new file. Pass -1 for an unknown size.
func (a *AdminClient) UploadWorkspaceFile(ctx context.Context, hash, path string, r io.Reader, size int64) error {
	body, err := a.workspaceStream(ctx, hash, http.MethodPut, path, r, size)
	if err != nil {
		return err
	}
	defer body.Close()
	_, err = io.Copy(io.Discard, body)
	return err
}

// DownloadWorkspaceFile returns a stream that the caller must close.
func (a *AdminClient) DownloadWorkspaceFile(ctx context.Context, hash, path string) (io.ReadCloser, error) {
	return a.workspaceStream(ctx, hash, http.MethodGet, path, nil, 0)
}

func (a *AdminClient) ListIdentities(ctx context.Context, query IdentityQuery) (IdentityPage, error) {
	params := monitorParams(query.Group, query.Namespace)
	if query.After != "" {
		params.Set("after", query.After)
	}
	if query.Limit != 0 {
		params.Set("limit", strconv.Itoa(query.Limit))
	}
	var result IdentityPage
	err := a.transport.doJSON(ctx, http.MethodGet, "/admin/v1/identities?"+params.Encode(), nil, &result)
	return result, err
}

func (a *AdminClient) ListTasks(ctx context.Context, namespace *string) ([]TaskInfo, error) {
	return a.ListTasksForGroup(ctx, nil, namespace)
}

func (a *AdminClient) ListTasksForGroup(ctx context.Context, group, namespace *string) ([]TaskInfo, error) {
	var result struct {
		Partial bool       `json:"partial"`
		Tasks   []TaskInfo `json:"tasks"`
	}
	err := a.transport.doJSON(ctx, http.MethodGet, scopedGroupURL("/admin/v1/tasks", group, namespace), nil, &result)
	if err == nil && result.Partial {
		return nil, NewError(503, "partial_result", "one or more workers did not report")
	}
	return result.Tasks, err
}

// TaskReference parses an admin task reference (`<job>` in standalone or `<node>.<subject>.<job>` in cluster mode).
func TaskReference(id string) (node, subject, job string, ok bool) {
	parts := strings.Split(id, ".")
	switch len(parts) {
	case 1:
		job = parts[0]
	case 3:
		node, subject, job = parts[0], parts[1], parts[2]
		if !strings.HasPrefix(node, "node_") || len(node) <= 5 || !ValidNamespace(node) || !ValidKey(subject) {
			return
		}
	default:
		return
	}
	if len(job) != 32 || strings.ToLower(job) != job {
		return
	}
	_, err := hex.DecodeString(job)
	ok = err == nil
	return
}

func (a *AdminClient) StopTask(ctx context.Context, id string) (TaskInfo, error) {
	var result TaskInfo
	if _, _, _, valid := TaskReference(id); !valid {
		return result, BadRequest("invalid task id")
	}
	err := a.transport.doJSON(ctx, http.MethodPost, "/admin/v1/tasks/"+id+"/stop", nil, &result)
	return result, err
}

// Cluster join, node operations & P2P live workspace migration

func (a *AdminClient) GetJoin(ctx context.Context) (JoinConfig, error) {
	var out JoinConfig
	err := a.transport.doJSON(ctx, http.MethodGet, "/admin/v1/cluster/join", nil, &out)
	return out, err
}

func (a *AdminClient) UpdateJoin(ctx context.Context, patch JoinUpdate) (JoinConfig, error) {
	var out JoinConfig
	b, err := json.Marshal(patch)
	if err != nil {
		return out, err
	}
	err = a.transport.doJSON(ctx, http.MethodPatch, "/admin/v1/cluster/join", bytes.NewReader(b), &out)
	return out, err
}

func (a *AdminClient) RevealJoin(ctx context.Context) (JoinSecret, error) {
	var out JoinSecret
	err := a.transport.doJSON(ctx, http.MethodPost, "/admin/v1/cluster/join/reveal", nil, &out)
	return out, err
}

func (a *AdminClient) RotateJoin(ctx context.Context) (JoinConfig, error) {
	var out JoinConfig
	err := a.transport.doJSON(ctx, http.MethodPost, "/admin/v1/cluster/join/rotate", nil, &out)
	return out, err
}

func (a *AdminClient) ListNodes(ctx context.Context) ([]NodeStatus, error) {
	var out struct {
		Nodes []NodeStatus `json:"nodes"`
	}
	err := a.transport.doJSON(ctx, http.MethodGet, "/admin/v1/nodes", nil, &out)
	return out.Nodes, err
}

func (a *AdminClient) nodeAction(ctx context.Context, id, method, suffix string) error {
	if !ValidNamespace(id) || !strings.HasPrefix(id, "node_") {
		return BadRequest("invalid node ID")
	}
	return a.transport.doJSON(ctx, method, "/admin/v1/nodes/"+id+suffix, nil, nil)
}

func (a *AdminClient) ApproveNode(ctx context.Context, id string) error {
	return a.nodeAction(ctx, id, http.MethodPost, "/approve")
}

func (a *AdminClient) DrainNode(ctx context.Context, id string) error {
	return a.nodeAction(ctx, id, http.MethodPost, "/drain")
}

func (a *AdminClient) ResumeNode(ctx context.Context, id string) error {
	return a.nodeAction(ctx, id, http.MethodPost, "/resume")
}

func (a *AdminClient) RemoveNode(ctx context.Context, id string) error {
	return a.nodeAction(ctx, id, http.MethodDelete, "")
}

func (a *AdminClient) MigrateWorkspaces(ctx context.Context, sourceNodeID string, in WorkspaceMigration) (WorkspaceMigrationResult, error) {
	var out WorkspaceMigrationResult
	if !ValidNamespace(sourceNodeID) || !strings.HasPrefix(sourceNodeID, "node_") {
		return out, BadRequest("invalid node ID")
	}
	data, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	err = a.transport.doJSON(ctx, http.MethodPost, "/admin/v1/nodes/"+sourceNodeID+"/migrate", bytes.NewReader(data), &out)
	return out, err
}
