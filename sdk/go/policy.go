package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
)

// An empty target addresses the default policy. Specify either a namespace
// or a hash returned by ListIdentities to override individual fields.
type PolicyTarget struct {
	Namespace    string
	IdentityHash string
}

// Network modes used by the network_mode policy field.
const (
	NetworkOpen int64 = iota
	NetworkDeny
	NetworkAllowlist
	NetworkPublic
)

type PolicyValues map[string]int64
type PolicyPatch map[string]*int64

type ResourcePolicy struct {
	NetworkAvailable bool              `json:"network_available"`
	Scope            string            `json:"scope"`
	Namespace        string            `json:"namespace,omitempty"`
	IdentityHash     string            `json:"identity_hash,omitempty"`
	Overrides        PolicyValues      `json:"overrides"`
	Effective        PolicyValues      `json:"effective"`
	Sources          map[string]string `json:"sources"`
	KernelAvailable  bool              `json:"kernel_available"`
	Usage            *ContainerUsage   `json:"usage,omitempty"`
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

// UpdatePolicy inherits a field when its patch value is nil. Zero is explicit.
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
