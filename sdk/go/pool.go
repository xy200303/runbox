package sandbox

// Isolation tiers supported by the host container pool.
const (
	IsolationShared    = "shared"
	IsolationDedicated = "dedicated"
	IsolationEphemeral = "ephemeral"
)

// Policy values stored in PolicyValues["isolation_mode"].
const (
	PolicyIsolationShared int64 = iota
	PolicyIsolationDedicated
	PolicyIsolationEphemeral
)

// Runtime engines used by container pool tiers.
const (
	RuntimeRunc  = "runc"
	RuntimeRunsc = "runsc"
)

// Policy values stored in PolicyValues["container_runtime"].
const (
	PolicyRuntimeRunc int64 = iota
	PolicyRuntimeRunsc
)

// ValidIsolation reports whether mode names a known container tier.
func ValidIsolation(mode string) bool {
	switch mode {
	case IsolationShared, IsolationDedicated, IsolationEphemeral:
		return true
	default:
		return false
	}
}

// IsolationFromPolicy maps numeric policy values to wire names.
func IsolationFromPolicy(v int64) string {
	switch v {
	case PolicyIsolationDedicated:
		return IsolationDedicated
	case PolicyIsolationEphemeral:
		return IsolationEphemeral
	default:
		return IsolationShared
	}
}

// RuntimeFromPolicy maps numeric policy values to OCI runtime names.
func RuntimeFromPolicy(v int64) string {
	if v == PolicyRuntimeRunsc {
		return RuntimeRunsc
	}
	return RuntimeRunc
}

// ResolveRequest carries optional placement hints for POST /v1/routes/resolve.
type ResolveRequest struct {
	Isolation        string   `json:"isolation,omitempty"`
	Stateless        bool     `json:"stateless,omitempty"`
	RequiredFeatures []string `json:"required_features,omitempty"`
}

// ExecutorState reports live activity inside one container executor.
type ExecutorState struct {
	ContainerID           string `json:"container_id,omitempty"`
	TenantMode            string `json:"tenant_mode"`
	BoundSubject          string `json:"bound_subject,omitempty"`
	GVisor                bool   `json:"gvisor,omitempty"`
	OneShot               bool   `json:"one_shot,omitempty"`
	Consumed              bool   `json:"consumed,omitempty"`
	ActiveOps             int    `json:"active_ops"`
	RunningJobs           int    `json:"running_jobs"`
	ActiveSessions        int    `json:"active_sessions"`
	LastActivityUnixMilli int64  `json:"last_activity_unix_ms,omitempty"`
}

// PoolStats summarizes the host container pool managed by runboxd.
type PoolStats struct {
	DockerAvailable bool   `json:"docker_available"`
	GVisorAvailable bool   `json:"gvisor_available"`
	Image           string `json:"image"`
	ImageReady      bool   `json:"image_ready"`
	ImagePulling    bool   `json:"image_pulling,omitempty"`
	ImageError      string `json:"image_error,omitempty"`
	SharedReady     int    `json:"shared_ready"`
	DedicatedActive int    `json:"dedicated_active"`
	EphemeralActive int    `json:"ephemeral_active"`
	WarmStandby     int    `json:"warm_standby"`
	WarmTarget      int    `json:"warm_target"`
}

// WorkspaceMigration requests or reports a live host-to-host workspace move.
type WorkspaceMigration struct {
	TargetNodeID string `json:"target_node_id"`
	Namespace    string `json:"namespace,omitempty"`
	IdentityHash string `json:"identity_hash,omitempty"`
}

// WorkspaceMigrationResult summarizes completed workspace transfers.
type WorkspaceMigrationResult struct {
	SourceNodeID string `json:"source_node_id"`
	TargetNodeID string `json:"target_node_id"`
	Moved        int    `json:"moved"`
	Bytes        int64  `json:"bytes"`
}
