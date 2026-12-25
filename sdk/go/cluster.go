package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// Route is a short-lived, identity-bound data-plane credential.
type Route struct {
	NodeID      string `json:"node_id"`
	Endpoint    string `json:"endpoint"`
	Isolation   string `json:"isolation,omitempty"`
	OneShot     bool   `json:"one_shot,omitempty"`
	Stateless   bool   `json:"stateless,omitempty"`
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
}

type JoinConfig struct {
	ControllerURL string `json:"controller_url"`
	TokenID       string `json:"token_id"`
	Approval      string `json:"approval"`
	Enabled       bool   `json:"enabled"`
	CanReveal     bool   `json:"can_reveal"`
}

type JoinUpdate struct {
	Approval *string `json:"approval,omitempty"`
	Enabled  *bool   `json:"enabled,omitempty"`
}

type JoinSecret struct {
	TokenID string `json:"token_id"`
	Token   string `json:"join_token"`
}

type Relocation struct {
	VolumeID     string `json:"volume_id"`
	Endpoint     string `json:"endpoint"`
	SourceFenced bool   `json:"source_fenced"`
}

type RestoreGrant struct {
	RestoreToken string    `json:"restore_token"`
	ExpiresAt    time.Time `json:"expires_at"`
}

type NodeStatus struct {
	Gateway       *GatewayStats    `json:"gateway,omitempty"`
	LeaseUntil    *time.Time       `json:"lease_until,omitempty"`
	RestoreUntil  *time.Time       `json:"restore_until,omitempty"`
	PolicyPending int64            `json:"policy_pending"`
	PolicyFailed  int64            `json:"policy_failed"`
	ID            string           `json:"node_id"`
	Endpoint      string           `json:"endpoint"`
	VolumeID      string           `json:"volume_id"`
	Status        string           `json:"status"`
	Version       string           `json:"version"`
	Features      map[string]bool  `json:"features,omitempty"`
	RegisteredAt  time.Time        `json:"registered_at"`
	LastHeartbeat *time.Time       `json:"last_heartbeat,omitempty"`
	Assignments   int64            `json:"assignments"`
	Running       int              `json:"running"`
	Queued        int              `json:"queued"`
	Volume        *VolumeStatus    `json:"volume,omitempty"`
	Container     *ContainerUsage  `json:"container,omitempty"`
	Applied       *AdmissionLimits `json:"applied,omitempty"`
	Schedulable   bool             `json:"schedulable"`
	Local         bool             `json:"local,omitempty"`
	Pool          *PoolStats       `json:"pool,omitempty"`
}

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
func (a *AdminClient) RelocateNode(ctx context.Context, id string, in Relocation) (RestoreGrant, error) {
	var out RestoreGrant
	if !ValidNamespace(id) || !strings.HasPrefix(id, "node_") {
		return out, BadRequest("invalid node ID")
	}
	data, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	err = a.transport.doJSON(ctx, http.MethodPost, "/admin/v1/nodes/"+id+"/relocate", bytes.NewReader(data), &out)
	return out, err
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
