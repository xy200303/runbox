// Package protocol defines internal wire headers, permission constants, and
// control payloads exchanged between host runboxd and container runbox-exec.
package protocol

import "time"

const (
	HeaderRequestID       = "X-Request-Id"
	HeaderExecSubject     = "X-Runbox-Exec-Subject"
	HeaderExecGroup       = "X-Runbox-Exec-Group"
	HeaderExecNamespace   = "X-Runbox-Exec-Namespace"
	HeaderExecUID         = "X-Runbox-Exec-UID"
	HeaderExecPermissions = "X-Runbox-Exec-Permissions"
)

const (
	TenantMulti  = "multi"
	TenantSingle = "single"
)

const (
	PermRead     = "files.read"
	PermWrite    = "files.write"
	PermExecute  = "execute"
	PermTransfer = "transfer"
)

// ExecStateSnapshot reports live container executor activity over /internal/v1/state.
type ExecStateSnapshot struct {
	ContainerID     string    `json:"container_id,omitempty"`
	TenantMode      string    `json:"tenant_mode"`
	BoundSubject    string    `json:"bound_subject,omitempty"`
	GVisor          bool      `json:"gvisor"`
	OneShot         bool      `json:"one_shot,omitempty"`
	Consumed        bool      `json:"consumed,omitempty"`
	ActiveCommands  int       `json:"active_commands"`
	ActiveSessions  int       `json:"active_sessions"`
	ActiveTerminals int       `json:"active_terminals"`
	RunningJobs     int       `json:"running_jobs"`
	Idle            bool      `json:"idle"`
	LastActivityAt  time.Time `json:"last_activity_at"`
}

// ExecEvictRequest asks a container executor to release cached helpers and sessions for an identity.
type ExecEvictRequest struct {
	IdentityHash string `json:"identity_hash"`
	UID          int    `json:"uid"`
	Force        bool   `json:"force"`
}
