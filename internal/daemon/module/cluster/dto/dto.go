// Package dto defines wire payloads exchanged between cluster Server and Worker nodes.
package dto

import (
	"time"

	transfercontract "github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/monitor"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type Registration struct {
	VolumeID string          `json:"volume_id"`
	Endpoint string          `json:"endpoint"`
	Version  string          `json:"version"`
	Features map[string]bool `json:"features"`
}

type Membership struct {
	ClusterID string `json:"cluster_id"`
	NodeID    string `json:"node_id"`
	NodeToken string `json:"node_token"`
	Epoch     string `json:"epoch"`
}

type Acknowledgement struct {
	Group    string `json:"group,omitempty"`
	Subject  string `json:"subject"`
	Delivery string `json:"delivery"`
	Failed   bool   `json:"failed,omitempty"`
}

type Heartbeat struct {
	KeyID       string                  `json:"key_id"`
	Revocations string                  `json:"revocations"`
	ClusterID   string                  `json:"cluster_id"`
	VolumeID    string                  `json:"volume_id"`
	Endpoint    string                  `json:"endpoint"`
	Epoch       string                  `json:"epoch"`
	Boot        string                  `json:"boot"`
	Version     string                  `json:"version"`
	Features    map[string]bool         `json:"features"`
	Healthy     bool                    `json:"healthy"`
	Volume      sandbox.VolumeStatus    `json:"volume"`
	Container   *sandbox.ContainerUsage `json:"container,omitempty"`
	Pool        *sandbox.PoolStats      `json:"pool,omitempty"`
	Gateway     admission.Snapshot      `json:"gateway"`
	Received    []Acknowledgement       `json:"received,omitempty"`
}

type AssignmentLease struct {
	Delivery  string               `json:"delivery"`
	Rules     sandbox.PolicyValues `json:"rules,omitempty"`
	Subject   string               `json:"subject"`
	Namespace string               `json:"namespace"`
	NodeID    string               `json:"node_id"`
	Epoch     string               `json:"epoch"`
}

type MigrateOrder struct {
	ID             string `json:"id"`
	Subject        string `json:"subject"`
	Namespace      string `json:"namespace,omitempty"`
	TargetEndpoint string `json:"target_endpoint"`
	ImportToken    string `json:"import_token"`
}

type StopRequest struct {
	Subject   string `json:"subject"`
	Namespace string `json:"namespace"`
	ID        string `json:"id"`
	Actor     string `json:"actor"`
	Request   string `json:"request"`
}

type Probe struct {
	Query            *monitor.Query                     `json:"query,omitempty"`
	File             *transfercontract.AdminFileRequest `json:"file,omitempty"`
	RetentionSeconds int                                `json:"retention_seconds,omitempty"`
	ID               string                             `json:"id"`
	Until            time.Time                          `json:"until"`
	Kind             string                             `json:"kind"`
	Subjects         []string                           `json:"subjects,omitempty"`
	Stop             *StopRequest                       `json:"stop,omitempty"`
	Migrate          *MigrateOrder                      `json:"migrate,omitempty"`
}

type Usage struct {
	Consumption *sandbox.ContainerUsage `json:"consumption,omitempty"`
	sandbox.Workload
	Jobs int       `json:"jobs,omitempty"`
	Seen time.Time `json:"seen,omitzero"`
}

type Report struct {
	Partial       bool                              `json:"partial,omitempty"`
	Insights      *sandbox.Insights                 `json:"insights,omitempty"`
	File          *transfercontract.AdminFileResult `json:"file,omitempty"`
	FileStatus    int                               `json:"file_status,omitempty"`
	Preview       *sandbox.CleanupPreview           `json:"preview,omitempty"`
	Usage         map[string]Usage                  `json:"usage,omitempty"`
	Tasks         []sandbox.TaskInfo                `json:"tasks,omitempty"`
	MigratedBytes int64                             `json:"migrated_bytes,omitempty"`
	Error         string                            `json:"error,omitempty"`
	Failed        bool                              `json:"failed,omitempty"`
	Missing       bool                              `json:"missing,omitempty"`
}

type Policy struct {
	Assets     map[string]string `json:"assets,omitempty"`
	PriorKey   []byte            `json:"prior_key,omitempty"`
	PriorUntil time.Time         `json:"prior_until,omitzero"`
	Probes     []Probe           `json:"probes,omitempty"`
	Status     string            `json:"status"`
	PublicKey  []byte            `json:"public_key,omitempty"`
	Expires    time.Time         `json:"expires_at,omitempty"`
	Limits     admission.Limits  `json:"limits"`
	Leases     []AssignmentLease `json:"leases,omitempty"`
	Revoked    []string          `json:"revoked,omitempty"`
}
