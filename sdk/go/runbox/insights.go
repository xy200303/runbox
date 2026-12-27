package runbox

import "time"

// Execution is a completed process. Command text, environment and output are never captured.
type Execution struct {
	Stateless    bool      `json:"stateless,omitempty"`
	IdentityHash string    `json:"identity_hash"`
	Group        string    `json:"group"`
	Namespace    string    `json:"namespace"`
	NodeID       string    `json:"node_id,omitempty"`
	Kind         string    `json:"kind"`
	FinishedAt   time.Time `json:"finished_at"`
	DurationMS   int64     `json:"duration_ms"`
	ExitCode     *int      `json:"exit_code,omitempty"`
	Reason       string    `json:"reason,omitempty"`
}

type ExecutionTotals struct {
	Completed  int   `json:"completed"`
	Failed     int   `json:"failed"`
	DurationMS int64 `json:"duration_ms"`
}

type Interval struct {
	Start time.Time `json:"start"`
	ExecutionTotals
}

type SandboxSample struct {
	OwnerErrorAt time.Time       `json:"owner_error_at,omitzero"`
	ID           string          `json:"id"`
	Image        string          `json:"image"`
	Isolation    string          `json:"isolation"`
	Runtime      string          `json:"runtime"`
	LastUsed     time.Time       `json:"last_used"`
	Running      int             `json:"running"`
	Queued       int             `json:"queued"`
	Standby      bool            `json:"standby"`
	Unavailable  bool            `json:"unavailable,omitempty"`
	CPUCoresUsed *float64        `json:"cpu_cores_used,omitempty"`
	Usage        *ContainerUsage `json:"usage,omitempty"`
}

type Machine struct {
	NodeID      string          `json:"node_id,omitempty"`
	CPUPercent  *float64        `json:"cpu_percent,omitempty"`
	MemoryTotal uint64          `json:"memory_total,omitempty"`
	MemoryUsed  uint64          `json:"memory_used"`
	Volume      VolumeStatus    `json:"volume"`
	Pool        *PoolStats      `json:"pool,omitempty"`
	Sandboxes   []SandboxSample `json:"sandboxes,omitempty"`
}

type Insights struct {
	ExecutionTotals
	Version             string      `json:"version"`
	Ready               bool        `json:"ready"`
	StartedAt           time.Time   `json:"started_at"`
	ObservedAt          time.Time   `json:"observed_at"`
	CoverageStart       time.Time   `json:"coverage_start"`
	Partial             bool        `json:"partial,omitempty"`
	Workspaces          int         `json:"workspaces"`
	ExecutingWorkspaces int         `json:"executing_workspaces"`
	Intervals           []Interval  `json:"intervals"`
	Recent              []Execution `json:"recent"`
	Failures            []Execution `json:"failures"`
	Machines            []Machine   `json:"machines,omitempty"`
}
