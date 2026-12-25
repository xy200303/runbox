package runbox

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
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

// Spaces & tokens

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

func (a *AdminClient) UpdateSpaceToken(ctx context.Context, idOrName string, patch SpacePatch) (TokenInfo, error) {
	var result TokenInfo
	if !validTokenOrSpaceRef(idOrName) {
		return result, BadRequest("invalid token id or space name")
	}
	data, err := json.Marshal(patch)
	if err != nil {
		return result, err
	}
	err = a.transport.doJSON(ctx, http.MethodPatch, "/admin/v1/tokens/"+url.PathEscape(idOrName), bytes.NewReader(data), &result)
	return result, err
}

func (a *AdminClient) RotateToken(ctx context.Context, idOrName string) (IssuedToken, error) {
	var result IssuedToken
	if !validTokenOrSpaceRef(idOrName) {
		return result, BadRequest("invalid token id or space name")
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
	var result struct {
		Events []AuditEvent `json:"events"`
	}
	err := a.transport.doJSON(ctx, http.MethodGet, "/admin/v1/audit", nil, &result)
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
	if namespace != nil {
		return path + "?namespace=" + url.QueryEscape(*namespace)
	}
	return path
}

func (a *AdminClient) Overview(ctx context.Context, namespace *string) (Overview, error) {
	var result Overview
	err := a.transport.doJSON(ctx, http.MethodGet, scopedURL("/admin/v1/overview", namespace), nil, &result)
	return result, err
}

func (a *AdminClient) ListNamespaces(ctx context.Context) ([]NamespaceInfo, error) {
	var result struct {
		Partial    bool            `json:"partial"`
		Namespaces []NamespaceInfo `json:"namespaces"`
	}
	err := a.transport.doJSON(ctx, http.MethodGet, "/admin/v1/namespaces", nil, &result)
	if err == nil && result.Partial {
		return nil, NewError(503, "partial_result", "one or more workers did not report")
	}
	return result.Namespaces, err
}

func (a *AdminClient) ListIdentities(ctx context.Context, query IdentityQuery) (IdentityPage, error) {
	params := url.Values{}
	if query.Namespace != nil {
		params.Set("namespace", *query.Namespace)
	}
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
	var result struct {
		Partial bool       `json:"partial"`
		Tasks   []TaskInfo `json:"tasks"`
	}
	err := a.transport.doJSON(ctx, http.MethodGet, scopedURL("/admin/v1/tasks", namespace), nil, &result)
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
