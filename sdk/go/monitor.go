package sandbox

import (
	"context"
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Workload counts admitted and waiting requests, including long-lived streams.
type Workload struct {
	Running int `json:"running"`
	Queued  int `json:"queued"`
}

type Overview struct {
	Partial bool `json:"partial,omitempty"`
	Workload
	ActiveIdentities int            `json:"active_identities"`
	RunningJobs      int            `json:"running_jobs"`
	ObservedAt       time.Time      `json:"observed_at"`
	Node             *NodeResources `json:"node,omitempty"`
}

// NodeResources is omitted for namespace-restricted views.
type NodeResources struct {
	Gateway            GatewayStats    `json:"gateway"`
	Volume             VolumeStatus    `json:"volume"`
	Rejected           uint64          `json:"rejected"`
	Canceled           uint64          `json:"canceled"`
	AllocationRejected uint64          `json:"allocation_rejected"`
	UploadBytes        int64           `json:"upload_bytes"`
	DownloadBytes      int64           `json:"download_bytes"`
	Container          *ContainerUsage `json:"container,omitempty"`
	Pool               *PoolStats      `json:"pool,omitempty"`
}

// Missing values indicate unavailable counters or unlimited ceilings.
type ContainerUsage struct {
	Network          *NetworkUsage `json:"network,omitempty"`
	PIDLimitEvents   *uint64       `json:"pid_limit_events,omitempty"`
	MemoryHighEvents *uint64       `json:"memory_high_events,omitempty"`
	MemoryMaxEvents  *uint64       `json:"memory_max_events,omitempty"`
	MemoryBytes      *uint64       `json:"memory_bytes,omitempty"`
	MemoryLimit      *uint64       `json:"memory_limit,omitempty"`
	MemoryPeak       *uint64       `json:"memory_peak,omitempty"`
	OOMKills         *uint64       `json:"oom_kills,omitempty"`
	PIDs             *uint64       `json:"pids,omitempty"`
	PIDLimit         *uint64       `json:"pid_limit,omitempty"`
	CPUUsageUS       *uint64       `json:"cpu_usage_us,omitempty"`
	CPUThrottledUS   *uint64       `json:"cpu_throttled_us,omitempty"`
	CPUCores         *float64      `json:"cpu_cores,omitempty"`
}

type NetworkUsage struct {
	Mode             uint32 `json:"mode"`
	IngressRate      uint64 `json:"ingress_bytes_per_second"`
	EgressRate       uint64 `json:"egress_bytes_per_second"`
	IngressBytes     uint64 `json:"ingress_bytes"`
	EgressBytes      uint64 `json:"egress_bytes"`
	IngressDropped   uint64 `json:"ingress_dropped_bytes"`
	EgressDropped    uint64 `json:"egress_dropped_bytes"`
	IngressThrottled uint64 `json:"ingress_throttled_bytes"`
	EgressThrottled  uint64 `json:"egress_throttled_bytes"`
}

// GatewayStats contains process-lifetime counters for one execution node.
type GatewayStats struct {
	Admitted uint64 `json:"admitted"`
	Rejected uint64 `json:"rejected"`
	Waited   uint64 `json:"waited"`
	WaitUS   uint64 `json:"wait_us"`
}

// NamespaceUsage samples active identity groups. Unavailable counters stay absent.
type NamespaceUsage struct {
	Active         int     `json:"active"`
	Sampled        int     `json:"sampled"`
	NetworkSampled int     `json:"network_sampled"`
	MemoryBytes    *uint64 `json:"memory_bytes,omitempty"`
	CPUUsageUS     *uint64 `json:"cpu_usage_us,omitempty"`
	PIDs           *uint64 `json:"pids,omitempty"`
	IngressBytes   *uint64 `json:"ingress_bytes,omitempty"`
	EgressBytes    *uint64 `json:"egress_bytes,omitempty"`
}

type NamespaceInfo struct {
	Usage NamespaceUsage `json:"usage"`
	Workload
	Namespace  string `json:"namespace"`
	Identities int    `json:"identities"`
}

type IdentityInfo struct {
	NodeID      string `json:"node_id,omitempty"`
	Unavailable bool   `json:"unavailable,omitempty"`
	Workload
	IdentityHash string    `json:"identity_hash"`
	Namespace    string    `json:"namespace"`
	CreatedAt    time.Time `json:"created_at"`
	LastSeenAt   time.Time `json:"last_seen_at,omitzero"`
}

type IdentityPage struct {
	Partial    bool           `json:"partial,omitempty"`
	Identities []IdentityInfo `json:"identities"`
	Next       string         `json:"next,omitempty"`
}

type TaskInfo struct {
	PolicyChanged bool       `json:"policy_changed,omitempty"`
	NodeID        string     `json:"node_id,omitempty"`
	JobID         string     `json:"job_id,omitempty"`
	ID            string     `json:"id"`
	IdentityHash  string     `json:"identity_hash"`
	Namespace     string     `json:"namespace"`
	StartedAt     time.Time  `json:"started_at"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
	Status        string     `json:"status"`
}

// Omit Namespace to inspect all granted namespaces. An explicit empty string
// selects unnamespaced identities only.
type IdentityQuery struct {
	Namespace *string
	After     string
	Limit     int
}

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

// TaskReference splits an administrative reference into the owner and the local job ID.
// Standalone management uses the unqualified job ID.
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
