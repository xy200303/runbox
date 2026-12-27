export type TokenRoleName = 'superadmin' | 'group_admin' | 'group_runner' | 'group_viewer'
export type GroupNetworkMode = 'public_only' | 'none' | 'full'
export type TerminationReason = 'oom_killed' | 'timeout' | 'pids_limit' | 'canceled'

export interface Session {
  token_id: string
  token_preview?: string
  token_role?: TokenRoleName | string
  groups?: string[]
  role: 'server' | 'standalone' | 'primary'
  cluster?: boolean
  version: string
  permissions: string[]
  namespaces?: string[] | null
  csrf_token: string
  expires_at: string
  grant_expires_at?: string
}

export interface Group {
  name: string
  description?: string
  workspace_dir?: string
  isolated?: boolean
  isolation?: 'shared' | 'dedicated' | 'ephemeral'
  image?: string
  cpus?: number
  memory_mb?: number
  pids?: number
  network_none?: boolean
  network_mode?: GroupNetworkMode
  runtime?: 'runc' | 'runsc'
  idle_ttl_seconds?: number
  default_timeout_seconds?: number
  max_upload_bytes?: number
  retention_seconds?: number
  built_in?: boolean
  total_identities?: number
  active_tokens?: number
  created_at: string
  updated_at: string
}

export interface Load {
  running: number
  queued: number
}
export interface Volume {
  available: boolean
  bytes_free: number
  bytes_total: number
  inodes_free: number
  inodes_total: number
  allocation_blocked: boolean
  reason?: string
}
export interface Usage {
  cpu_usage_us?: number
  cpu_throttled_us?: number
  pid_limit_events?: number
  memory_high_events?: number
  memory_max_events?: number
  network?: {
    mode: number
    ingress_bytes_per_second: number
    egress_bytes_per_second: number
    ingress_bytes: number
    egress_bytes: number
    ingress_dropped_bytes: number
    egress_dropped_bytes: number
    ingress_throttled_bytes: number
    egress_throttled_bytes: number
  }
  memory_bytes?: number
  memory_limit?: number
  memory_peak?: number
  pids?: number
  pid_limit?: number
  cpu_cores?: number
  oom_kills?: number
}
export interface GatewayStats {
  admitted: number
  rejected: number
  waited: number
  wait_us: number
}

export interface PoolStats {
  docker_available: boolean
  gvisor_available: boolean
  image: string
  image_ready: boolean
  image_pulling?: boolean
  image_error?: string
  shared_ready: number
  dedicated_active: number
  ephemeral_active: number
  warm_standby: number
  warm_target: number
}

export interface MigrationResult {
  source_node_id: string
  target_node_id: string
  moved: number
  bytes: number
}

export interface Overview extends Load {
  partial?: boolean
  observed_at: string
  active_identities: number
  running_jobs: number
  node?: {
    gateway: GatewayStats
    volume: Volume
    container?: Usage
    pool?: PoolStats
    upload_bytes: number
    download_bytes: number
    rejected: number
    canceled: number
    allocation_rejected: number
  }
}
export interface Namespace extends Load {
  group?: string
  namespace: string
  identities: number
  usage: {
    active: number
    sampled: number
    network_sampled: number
    memory_bytes?: number
    pids?: number
    cpu_usage_us?: number
    ingress_bytes?: number
    egress_bytes?: number
  }
}
export interface Identity extends Load {
  node_id?: string
  unavailable?: boolean
  group?: string
  identity_hash: string
  namespace: string
  created_at: string
  last_seen_at?: string
}
export interface Task {
  node_id?: string
  job_id?: string
  policy_changed?: boolean
  id: string
  group?: string
  identity_hash: string
  namespace: string
  started_at: string
  finished_at?: string
  status: string
  termination_reason?: TerminationReason
  oom_killed?: boolean
  timed_out?: boolean
}
export interface Limits {
  max_concurrency: number
  max_identity_concurrency: number
  max_queue: number
  retention_seconds: number
  sweep_interval_seconds: number
  min_free_bytes: number
  min_free_inodes: number
}
export interface Settings {
  volume: Volume
  defaults: Limits
  overrides: Partial<Limits>
  effective: Limits & Load
}
export interface Worker extends Load {
  node_id: string
  endpoint: string
  volume_id: string
  status: string
  version: string
  features?: Record<string, boolean>
  registered_at: string
  last_heartbeat?: string
  gateway?: GatewayStats
  lease_until?: string
  assignments: number
  volume?: Volume
  container?: Usage
  policy_pending: number
  policy_failed: number
  applied?: Limits
  schedulable?: boolean
  local?: boolean
  pool?: PoolStats
}
export interface Join {
  controller_url: string
  token_id: string
  approval: 'manual' | 'auto'
  enabled: boolean
  can_reveal: boolean
}
export interface Cluster {
  nodes: Worker[]
  join: Join
}
export interface Token {
  id: string
  is_master?: boolean
  token_preview?: string
  label?: string
  role?: TokenRoleName | string
  groups?: string[]
  name?: string
  description?: string
  workspace_dir?: string
  isolated?: boolean
  isolation?: 'shared' | 'dedicated' | 'ephemeral'
  image?: string
  cpus?: number
  memory_mb?: number
  pids?: number
  network_none?: boolean
  network_mode?: GroupNetworkMode
  runtime?: 'runc' | 'runsc'
  idle_ttl_seconds?: number
  default_timeout_seconds?: number
  max_upload_bytes?: number
  retention_seconds?: number
  purpose?: 'master' | 'admin' | 'business'
  permissions: string[]
  namespaces?: string[]
  created_at: string
  last_used_at?: string
  expires_at?: string
  grace_until?: string
  replaced_by?: string
  revoked_at?: string
  revocation?: { access_until: string; workers: number; confirmed: number }
}
export interface Audit {
  id: number
  created_at: string
  request_id: string
  actor: string
  action: string
  target: string
  group?: string
  changes?: string
  replacement?: string
  namespaces?: string[]
}

export interface Execution {
  stateless?: boolean
  identity_hash: string
  group: string
  namespace: string
  node_id?: string
  kind: 'command' | 'job' | 'terminal' | 'session'
  finished_at: string
  duration_ms: number
  exit_code?: number
  reason?: string
}

export interface SandboxSample extends Load {
  id: string
  image: string
  isolation: string
  runtime: string
  last_used: string
  standby: boolean
  unavailable?: boolean
  owner_error_at?: string
  cpu_cores_used?: number
  usage?: Usage
}
export interface Machine {
  node_id?: string
  cpu_percent?: number
  memory_total?: number
  memory_used: number
  volume: Volume
  pool?: PoolStats
  sandboxes?: SandboxSample[]
}
export interface Totals {
  completed: number
  failed: number
  duration_ms: number
}
export interface Insights extends Totals {
  version: string
  ready: boolean
  started_at: string
  observed_at: string
  coverage_start: string
  partial?: boolean
  workspaces: number
  executing_workspaces: number
  intervals: (Totals & { start: string })[]
  recent: Execution[]
  failures: Execution[]
  machines?: Machine[]
}
