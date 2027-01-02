package runbox

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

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

// Network modes used by PolicyValues["network_mode"].
const (
	NetworkOpen int64 = iota
	NetworkDeny
	NetworkAllowlist
	NetworkPublic
)

// Group container network egress modes.
const (
	GroupNetworkPublicOnly = "public_only"
	GroupNetworkNone       = "none"
	GroupNetworkFull       = "full"
)

// Built-in Casbin RBAC role names for tokens.
const (
	RoleSuperadmin  = "superadmin"
	RoleGroupAdmin  = "group_admin"
	RoleGroupRunner = "group_runner"
	RoleGroupViewer = "group_viewer"
)

// Structured process termination reasons reported on Result, Job, and TaskInfo.
const (
	TerminationOOMKilled = "oom_killed"
	TerminationTimeout   = "timeout"
	TerminationPIDsLimit = "pids_limit"
	TerminationCanceled  = "canceled"
)

// ValidGroupNetworkMode reports whether mode is an accepted group network egress mode.
func ValidGroupNetworkMode(mode string) bool {
	switch mode {
	case "", GroupNetworkPublicOnly, GroupNetworkNone, GroupNetworkFull:
		return true
	default:
		return false
	}
}

// ValidTokenRole reports whether role names one of the built-in Casbin RBAC roles.
func ValidTokenRole(role string) bool {
	switch role {
	case RoleSuperadmin, RoleGroupAdmin, RoleGroupRunner, RoleGroupViewer:
		return true
	default:
		return false
	}
}

// ValidIsolation reports whether mode names a supported container tier.
func ValidIsolation(mode string) bool {
	switch mode {
	case IsolationShared, IsolationDedicated, IsolationEphemeral:
		return true
	default:
		return false
	}
}

// IsolationFromPolicy maps numeric policy values to wire tier names.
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

// Identity selects a workspace independently of the bearer credential.
type Identity struct {
	ID        string `json:"identity"`
	Namespace string `json:"namespace,omitempty"`
	Group     string `json:"group,omitempty"`
}

func NewIdentity(id string) Identity               { return Identity{ID: id} }
func ScopedIdentity(namespace, id string) Identity { return Identity{ID: id, Namespace: namespace} }
func GroupScopedIdentity(group, namespace, id string) Identity {
	return Identity{ID: id, Namespace: namespace, Group: group}
}

func (i Identity) Validate() *Error {
	if !ValidIdentity(i.ID) {
		return BadRequest("identity must contain 1-256 visible ASCII characters without spaces")
	}
	if i.Namespace != "" && !ValidNamespace(i.Namespace) {
		return BadRequest("invalid namespace")
	}
	if i.Group != "" && !ValidNamespace(i.Group) {
		return BadRequest("invalid group")
	}
	return nil
}

// CanonicalKey hashes the exact group, namespace and identity bytes into a 64-char hex digest.
// The default group preserves the historical (namespace, identity) hash for backwards compatibility.
func (i Identity) CanonicalKey() (string, error) {
	if err := i.Validate(); err != nil {
		return "", err
	}
	input := i.ID
	if i.Namespace != "" {
		input = i.Namespace + "\x00" + input
	}
	if i.Group != "" && i.Group != "default" {
		input = "group:" + i.Group + "\x00" + input
	}
	sum := sha256.Sum256([]byte(input))
	return hex.EncodeToString(sum[:]), nil
}

// ValidKey reports whether key is a 64-char lowercase hex SHA-256 identity hash.
func ValidKey(key string) bool {
	if len(key) != sha256.Size*2 || strings.ToLower(key) != key {
		return false
	}
	_, err := hex.DecodeString(key)
	return err == nil
}

// ValidIdentity accepts opaque visible ASCII identifiers (1..256 chars, no whitespace).
func ValidIdentity(token string) bool {
	if token == "" || len(token) > 256 {
		return false
	}
	for _, r := range token {
		if r < 0x21 || r > 0x7e {
			return false
		}
	}
	return true
}

// ValidNamespace reports whether s is a strict namespace / space identifier.
func ValidNamespace(s string) bool {
	if s == "" || len(s) > 128 || s == "." || s == ".." {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

// NormalizeRel validates a workspace-relative forward-slash UTF-8 path without mutating it.
func NormalizeRel(p string) (string, error) {
	if p == "" || !utf8.ValidString(p) || strings.ContainsRune(p, '\\') ||
		(len(p) >= 2 && p[1] == ':' && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z'))) {
		return "", BadRequest("expected a UTF-8 relative path using forward slashes")
	}
	if strings.IndexFunc(p, unicode.IsControl) >= 0 {
		return "", BadRequest("path contains control characters")
	}
	for part := range strings.SplitSeq(p, "/") {
		if part == "" || part == "." || part == ".." {
			return "", BadRequest("invalid path segment")
		}
	}
	return p, nil
}

// Execution & file models

type Result struct {
	ExitCode          int      `json:"exit_code"`
	Stdout            string   `json:"stdout"`
	Files             []Output `json:"files"`
	QueueMS           int64    `json:"queue_ms"`
	DurationMS        int64    `json:"duration_ms,omitempty"`
	TerminationReason string   `json:"termination_reason,omitempty"`
	OOMKilled         bool     `json:"oom_killed,omitempty"`
	TimedOut          bool     `json:"timed_out,omitempty"`
	// LogPath is the workspace-relative path of the complete output log when
	// the caller requested one or the inline output limit was exceeded.
	LogPath string `json:"log_path,omitempty"`
	// OutputLines and OutputBytes count the complete output before inline
	// truncation, after secret scrubbing.
	OutputLines int64 `json:"output_lines,omitempty"`
	OutputBytes int64 `json:"output_bytes,omitempty"`
	// OutputTruncated reports that only a bounded preview was returned inline.
	OutputTruncated bool `json:"output_truncated,omitempty"`
	// OutputPreview carries the tail of a bounded terminal or the prefix
	// sent before a command stream reached its limit.
	OutputPreview string `json:"output_preview,omitempty"`
	// LogTruncated reports that the log itself hit the server's size limit.
	LogTruncated bool `json:"log_truncated,omitempty"`
}

type Output struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Size int64  `json:"size"`
}

type UploadedFile struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type FileUpload struct {
	Path   string
	Reader io.Reader
	Size   int64
}

type ExecRequest struct {
	SkipOutputs bool
	Command     string
	Timeout     time.Duration
	Files       []FileUpload
	Secrets     map[string]string
	// MaxOutputLines and MaxOutputTokens bound inline output. When either is
	// exceeded, the complete output is saved to a workspace log and LogPath is
	// returned by the server.
	MaxOutputLines  int
	MaxOutputTokens int
	// OutputLog saves the complete output to this workspace-relative path even
	// when it stays below the inline limit.
	OutputLog string
}

type Command struct {
	SkipOutputs     bool              `json:"skip_outputs,omitempty"`
	Command         string            `json:"command"`
	TimeoutSeconds  int               `json:"timeout_seconds,omitempty"`
	Secrets         map[string]string `json:"secrets,omitempty"`
	MaxOutputLines  int               `json:"max_output_lines,omitempty"`
	MaxOutputTokens int               `json:"max_output_tokens,omitempty"`
	OutputLog       string            `json:"output_log,omitempty"`
}

// FileOperation is scoped to a single workspace. Destination is a folder for
// copy/move (empty means root), or a new leaf name for rename.
type FileOperation struct {
	Action      string   `json:"action"`
	Paths       []string `json:"paths"`
	Destination string   `json:"destination,omitempty"`
}

type FileOutcome struct {
	Path  string `json:"path"`
	Error string `json:"error,omitempty"`
}

type FileResults struct {
	Results []FileOutcome `json:"results"`
}

// WorkspaceTransferRequest asks for a single-use URL on the workspace owner.
type WorkspaceTransferRequest struct {
	Method string `json:"method"`
	Path   string `json:"path"`
}

type WorkspaceTransfer struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

// DirectoryPage contains one level of names and metadata in filesystem order.
type DirectoryPage struct {
	ReadOnly bool        `json:"readonly,omitempty"`
	Entries  []ListEntry `json:"entries"`
	Next     int         `json:"next,omitempty"`
}

type ListEntry struct {
	Mounted  bool   `json:"mounted,omitempty"`
	ReadOnly bool   `json:"readonly,omitempty"`
	IsLink   bool   `json:"is_link,omitempty"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	IsDir    bool   `json:"is_dir"`
	Modified string `json:"modified"`
}

type PathOptions struct {
	Range string
}

type PathMeta struct {
	Name        string
	Size        int64
	ContentType string
}

type TransferRequest struct {
	Method     string `json:"method"`
	Path       string `json:"path"`
	MaxBytes   int64  `json:"max_bytes"`
	Origin     string `json:"origin,omitempty"`
	TTLSeconds int    `json:"ttl_seconds,omitempty"`
}

type Transfer struct {
	Token     string    `json:"token,omitempty"`
	URL       string    `json:"url,omitempty"`
	Method    string    `json:"method"`
	Path      string    `json:"path"`
	MaxBytes  int64     `json:"max_bytes"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Sessions, jobs, text & streaming models

type SessionOptions struct {
	Runtime            string `json:"runtime"`
	IdleTimeoutSeconds int    `json:"idle_timeout_seconds,omitempty"`
	LifetimeSeconds    int    `json:"lifetime_seconds,omitempty"`
}

type SessionCode struct {
	Code            string            `json:"code"`
	TimeoutSeconds  int               `json:"timeout_seconds,omitempty"`
	Secrets         map[string]string `json:"secrets,omitempty"`
	MaxOutputLines  int               `json:"max_output_lines,omitempty"`
	MaxOutputTokens int               `json:"max_output_tokens,omitempty"`
	OutputLog       string            `json:"output_log,omitempty"`
}

type Session struct {
	ID                 string    `json:"id"`
	Runtime            string    `json:"runtime"`
	Status             string    `json:"status"`
	StartedAt          time.Time `json:"started_at"`
	LastActiveAt       time.Time `json:"last_active_at"`
	ExpiresAt          time.Time `json:"expires_at"`
	IdleTimeoutSeconds int       `json:"idle_timeout_seconds"`
}

type Job struct {
	ID                string     `json:"id"`
	Status            string     `json:"status"`
	StartedAt         time.Time  `json:"started_at"`
	FinishedAt        *time.Time `json:"finished_at,omitempty"`
	ExitCode          *int       `json:"exit_code,omitempty"`
	OutputBytes       int64      `json:"output_bytes"`
	Error             string     `json:"error,omitempty"`
	TerminationReason string     `json:"termination_reason,omitempty"`
	OOMKilled         bool       `json:"oom_killed,omitempty"`
	TimedOut          bool       `json:"timed_out,omitempty"`
	LogPath           string     `json:"log_path,omitempty"`
	OutputLines       int64      `json:"output_lines,omitempty"`
	LogTruncated      bool       `json:"log_truncated,omitempty"`
}

type JobOutput struct {
	Output       string `json:"output"`
	Offset       int64  `json:"offset"`
	NextOffset   int64  `json:"next_offset"`
	DroppedBytes int64  `json:"dropped_bytes"`
	Status       string `json:"status"`
	Done         bool   `json:"done"`
	LogPath      string `json:"log_path,omitempty"`
}

// EventHeartbeat is an NDJSON keep-alive event sent while a streamed command
// is quiet. It carries no output; Stream skips it.
const EventHeartbeat = "heartbeat"

type Event struct {
	// LogOnOverflow saves the terminal transcript only if its preview is truncated.
	LogOnOverflow   bool    `json:"log_on_overflow,omitempty"`
	MaxOutputLines  int     `json:"max_output_lines,omitempty"`
	MaxOutputTokens int     `json:"max_output_tokens,omitempty"`
	OutputLog       string  `json:"output_log,omitempty"`
	Type            string  `json:"type"`
	Data            string  `json:"data,omitempty"`
	Result          *Result `json:"result,omitempty"`
	Error           *Error  `json:"error,omitempty"`
	Cols            uint16  `json:"cols,omitempty"`
	Rows            uint16  `json:"rows,omitempty"`
	Command         string  `json:"command,omitempty"`
	TimeoutSeconds  int     `json:"timeout_seconds,omitempty"`
}

type PatchRequest struct {
	Diff  string `json:"diff"`
	Check bool   `json:"check,omitempty"`
}

type PatchResult struct {
	Applied bool `json:"applied"`
}

type TextRange struct {
	StartLine int `json:"start_line,omitempty"`
	EndLine   int `json:"end_line,omitempty"`
	Offset    int `json:"offset,omitempty"`
	MaxLines  int `json:"max_lines,omitempty"`
	MaxTokens int `json:"max_tokens,omitempty"`
}

type TextPage struct {
	StartByte  int    `json:"start_byte,omitempty"`
	Content    string `json:"content"`
	StartLine  int    `json:"start_line"`
	EndLine    int    `json:"end_line"`
	TotalLines int    `json:"total_lines"`
	NextByte   int    `json:"next_byte,omitempty"`
}

type Edit struct {
	OldText   string `json:"old_text"`
	NewText   string `json:"new_text"`
	StartLine int    `json:"start_line,omitempty"`
}

// Capabilities, health, spaces, policies, monitoring & cluster models

type Limits struct {
	MaxUploadBytes   int64 `json:"max_upload_bytes"`
	MaxCommandBytes  int64 `json:"max_command_bytes"`
	MaxAttachments   int   `json:"max_attachments"`
	MaxStdoutBytes   int   `json:"max_stdout_bytes"`
	MaxOutputFiles   int   `json:"max_output_files"`
	MaxOutputBytes   int64 `json:"max_output_bytes"`
	MaxBatchFiles    int   `json:"max_batch_files"`
	MaxBatchBytes    int64 `json:"max_batch_bytes"`
	RetentionSeconds int64 `json:"retention_seconds"`
	DefaultTimeout   int64 `json:"default_timeout_seconds"`
	MaxTimeout       int64 `json:"max_timeout_seconds"`
}

type Capabilities struct {
	Role     string          `json:"role"`
	Version  string          `json:"version"`
	OS       string          `json:"os"`
	Arch     string          `json:"arch"`
	Limits   Limits          `json:"limits"`
	Features map[string]bool `json:"features"`
}

type Health struct {
	Status        string `json:"status"`
	Version       string `json:"version"`
	UptimeSeconds int64  `json:"uptime_seconds"`
}

type SpaceSpec struct {
	Name                  string  `json:"name,omitempty"`
	Description           string  `json:"description,omitempty"`
	WorkspaceDir          string  `json:"workspace_dir,omitempty"`
	Isolated              bool    `json:"isolated,omitempty"`
	Isolation             string  `json:"isolation,omitempty"`
	Image                 string  `json:"image,omitempty"`
	CPUs                  float64 `json:"cpus,omitempty"`
	MemoryMB              int64   `json:"memory_mb,omitempty"`
	PIDs                  int64   `json:"pids,omitempty"`
	NetworkNone           bool    `json:"network_none,omitempty"`
	NetworkMode           string  `json:"network_mode,omitempty"`
	Runtime               string  `json:"runtime,omitempty"`
	IdleTTLSeconds        int     `json:"idle_ttl_seconds,omitempty"`
	DefaultTimeoutSeconds int     `json:"default_timeout_seconds,omitempty"`
	MaxUploadBytes        int64   `json:"max_upload_bytes,omitempty"`
	RetentionSeconds      int64   `json:"retention_seconds,omitempty"`
}

type SpacePatch struct {
	Description           *string  `json:"description,omitempty"`
	WorkspaceDir          *string  `json:"workspace_dir,omitempty"`
	Isolated              *bool    `json:"isolated,omitempty"`
	Isolation             *string  `json:"isolation,omitempty"`
	Image                 *string  `json:"image,omitempty"`
	CPUs                  *float64 `json:"cpus,omitempty"`
	MemoryMB              *int64   `json:"memory_mb,omitempty"`
	PIDs                  *int64   `json:"pids,omitempty"`
	NetworkNone           *bool    `json:"network_none,omitempty"`
	NetworkMode           *string  `json:"network_mode,omitempty"`
	Runtime               *string  `json:"runtime,omitempty"`
	IdleTTLSeconds        *int     `json:"idle_ttl_seconds,omitempty"`
	DefaultTimeoutSeconds *int     `json:"default_timeout_seconds,omitempty"`
	MaxUploadBytes        *int64   `json:"max_upload_bytes,omitempty"`
	RetentionSeconds      *int64   `json:"retention_seconds,omitempty"`
}

// GroupSpec and GroupPatch describe business group container pools and quotas.
type GroupSpec = SpaceSpec
type GroupPatch = SpacePatch

type GroupInfo struct {
	GroupSpec
	BuiltIn         bool      `json:"built_in,omitempty"`
	TotalIdentities int       `json:"total_identities,omitempty"`
	ActiveTokens    int       `json:"active_tokens,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type TokenGrant struct {
	SpaceSpec
	Label       string     `json:"label,omitempty"`
	Role        string     `json:"role,omitempty"`
	Groups      []string   `json:"groups,omitempty"`
	Purpose     string     `json:"purpose,omitempty"`
	Permissions []string   `json:"permissions,omitempty"`
	Namespaces  []string   `json:"namespaces,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
}

type TokenPatch struct {
	SpacePatch
	Label  *string   `json:"label,omitempty"`
	Role   *string   `json:"role,omitempty"`
	Groups *[]string `json:"groups,omitempty"`
}

type RotateTokenOptions struct {
	GraceSeconds int `json:"grace_seconds,omitempty"`
}

type RevocationStatus struct {
	AccessUntil time.Time `json:"access_until"`
	Workers     int       `json:"workers"`
	Confirmed   int       `json:"confirmed"`
}

type TokenInfo struct {
	Revocation   *RevocationStatus `json:"revocation,omitempty"`
	IsMaster     bool              `json:"is_master,omitempty"`
	TokenPreview string            `json:"token_preview,omitempty"`
	GraceUntil   *time.Time        `json:"grace_until,omitempty"`
	ReplacedBy   string            `json:"replaced_by,omitempty"`
	TokenGrant
	ID         string     `json:"id"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

type IssuedToken struct {
	TokenInfo
	Token string `json:"token"`
}

type AuditEvent struct {
	ID          uint64    `json:"id"`
	CreatedAt   time.Time `json:"created_at"`
	RequestID   string    `json:"request_id"`
	Actor       string    `json:"actor"`
	Action      string    `json:"action"`
	Target      string    `json:"target"`
	Group       string    `json:"group,omitempty"`
	Changes     string    `json:"changes,omitempty"`
	Replacement string    `json:"replacement,omitempty"`
	Namespaces  []string  `json:"namespaces,omitempty"`
}

type VolumeStatus struct {
	Available         bool   `json:"available"`
	BytesFree         uint64 `json:"bytes_free"`
	BytesTotal        uint64 `json:"bytes_total"`
	InodesFree        uint64 `json:"inodes_free"`
	InodesTotal       uint64 `json:"inodes_total"`
	AllocationBlocked bool   `json:"allocation_blocked"`
	Reason            string `json:"reason,omitempty"`
}

type AdmissionLimits struct {
	RetentionSeconds       int `json:"retention_seconds"`
	SweepIntervalSeconds   int `json:"sweep_interval_seconds"`
	MinFreeBytes           int `json:"min_free_bytes"`
	MinFreeInodes          int `json:"min_free_inodes"`
	MaxConcurrency         int `json:"max_concurrency"`
	MaxIdentityConcurrency int `json:"max_identity_concurrency"`
	MaxQueue               int `json:"max_queue"`
}

type Settings struct {
	Volume    VolumeStatus    `json:"volume"`
	Defaults  AdmissionLimits `json:"defaults"`
	Overrides map[string]int  `json:"overrides"`
	Effective struct {
		AdmissionLimits
		Admitted           uint64 `json:"admitted"`
		Waited             uint64 `json:"waited"`
		WaitUS             uint64 `json:"wait_us"`
		AllocationRejected uint64 `json:"allocation_rejected"`
		Running            int    `json:"running"`
		Queued             int    `json:"queued"`
		Rejected           uint64 `json:"rejected"`
		Canceled           uint64 `json:"canceled"`
	} `json:"effective"`
}

type CleanupPreview struct {
	RetentionSeconds int  `json:"retention_seconds"`
	Eligible         int  `json:"eligible"`
	Active           int  `json:"active"`
	Partial          bool `json:"partial"`
}

type PolicyTarget struct {
	Namespace    string
	IdentityHash string
}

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

type GatewayStats struct {
	Admitted uint64 `json:"admitted"`
	Rejected uint64 `json:"rejected"`
	Waited   uint64 `json:"waited"`
	WaitUS   uint64 `json:"wait_us"`
}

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
	Group      string `json:"group,omitempty"`
	Namespace  string `json:"namespace"`
	Identities int    `json:"identities"`
}

type IdentityInfo struct {
	NodeID      string `json:"node_id,omitempty"`
	Unavailable bool   `json:"unavailable,omitempty"`
	Workload
	Group        string    `json:"group,omitempty"`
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

type IdentityQuery struct {
	Group     *string
	Namespace *string
	After     string
	Limit     int
}

type TaskInfo struct {
	PolicyChanged     bool       `json:"policy_changed,omitempty"`
	NodeID            string     `json:"node_id,omitempty"`
	JobID             string     `json:"job_id,omitempty"`
	ID                string     `json:"id"`
	Group             string     `json:"group,omitempty"`
	IdentityHash      string     `json:"identity_hash"`
	Namespace         string     `json:"namespace"`
	StartedAt         time.Time  `json:"started_at"`
	FinishedAt        *time.Time `json:"finished_at,omitempty"`
	Status            string     `json:"status"`
	TerminationReason string     `json:"termination_reason,omitempty"`
	OOMKilled         bool       `json:"oom_killed,omitempty"`
	TimedOut          bool       `json:"timed_out,omitempty"`
}

type ResolveRequest struct {
	Isolation        string   `json:"isolation,omitempty"`
	Stateless        bool     `json:"stateless,omitempty"`
	RequiredFeatures []string `json:"required_features,omitempty"`
}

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

type NodeStatus struct {
	Gateway       *GatewayStats    `json:"gateway,omitempty"`
	LeaseUntil    *time.Time       `json:"lease_until,omitempty"`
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

type WorkspaceMigration struct {
	TargetNodeID string `json:"target_node_id"`
	Namespace    string `json:"namespace,omitempty"`
	IdentityHash string `json:"identity_hash,omitempty"`
}

type WorkspaceMigrationResult struct {
	SourceNodeID string `json:"source_node_id"`
	TargetNodeID string `json:"target_node_id"`
	Moved        int    `json:"moved"`
	Bytes        int64  `json:"bytes"`
}
