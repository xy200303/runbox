import { Readable } from 'node:stream'
import { chunksOf } from './multipart.js'
import { nodePath } from './routes.js'
import type { IsolationTier, JoinConfig, NodeStatus, PoolStats, WorkspaceMigration, WorkspaceMigrationResult } from './routes.js'
import type { TerminationReason } from './operations.js'
import type { ByteStream, UploadedFile, ListEntry, BuiltinTokenRole, GroupEgressMode } from './types.js'
import { HttpClient, RunboxError, validScopeName, toError, type StreamInit } from './http.js'

export interface FileOperation {
  action: 'create' | 'mkdir' | 'copy' | 'move' | 'rename' | 'delete'
  paths: string[]
  destination?: string
}

export interface AdminClientOptions {
  baseUrl: string
  token: string
  fetch?: typeof fetch
}

export interface SpaceSpec {
  name: string
  description?: string
  workspace_dir?: string
  isolated?: boolean
  isolation?: IsolationTier
  image?: string
  cpus?: number
  memory_mb?: number
  pids?: number
  network_none?: boolean
  network_mode?: GroupEgressMode
  runtime?: 'runc' | 'runsc'
  idle_ttl_seconds?: number
  default_timeout_seconds?: number
  max_upload_bytes?: number
  retention_seconds?: number
}

export type SpacePatch = Partial<Omit<SpaceSpec, 'name'>>
export type GroupSpec = SpaceSpec
export type GroupPatch = SpacePatch

export interface GroupInfo extends GroupSpec {
  built_in?: boolean
  total_identities?: number
  active_tokens?: number
  created_at: string
  updated_at: string
}

export interface TokenGrant extends Partial<SpaceSpec> {
  label?: string
  role?: BuiltinTokenRole
  groups?: string[]
  purpose?: 'master' | 'admin' | 'business'
  permissions?: string[]
  namespaces?: string[]
  expires_at?: string
}

export interface TokenPatch extends SpacePatch {
  label?: string
  role?: BuiltinTokenRole
  groups?: string[]
}

export interface TokenInfo extends TokenGrant {
  id: string
  is_master?: boolean
  token_preview?: string
  grace_until?: string
  replaced_by?: string
  created_at: string
  last_used_at?: string
  revoked_at?: string
  revocation?: { access_until: string; workers: number; confirmed: number }
}

export interface IssuedToken extends TokenInfo {
  token: string
}

export interface AuditEvent {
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

export interface Workload {
  running: number
  queued: number
}

export const NetworkMode = { Open: 0, Deny: 1, Allowlist: 2, Public: 3 } as const
export interface NetworkUsage {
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
export interface GatewayStats {
  admitted: number
  rejected: number
  waited: number
  wait_us: number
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

export interface SandboxSample extends Workload {
  id: string
  image: string
  isolation: string
  runtime: string
  last_used: string
  standby: boolean
  unavailable?: boolean
  owner_error_at?: string
  cpu_cores_used?: number
  usage?: NonNullable<Overview['node']>['container']
}
export interface Machine {
  node_id?: string
  cpu_percent?: number
  memory_total?: number
  memory_used: number
  volume: VolumeStatus
  pool?: PoolStats
  sandboxes?: SandboxSample[]
}
export interface ExecutionTotals {
  completed: number
  failed: number
  duration_ms: number
}
export interface Insights extends ExecutionTotals {
  version: string
  ready: boolean
  started_at: string
  observed_at: string
  coverage_start: string
  partial?: boolean
  workspaces: number
  executing_workspaces: number
  intervals: (ExecutionTotals & { start: string })[]
  recent: Execution[]
  failures: Execution[]
  machines?: Machine[]
}

export interface Overview extends Workload {
  partial?: boolean
  observed_at: string
  active_identities: number
  running_jobs: number
  node?: {
    gateway: GatewayStats
    volume: VolumeStatus
    rejected: number
    canceled: number
    allocation_rejected: number
    upload_bytes: number
    download_bytes: number
    container?: Partial<Record<'memory_bytes' | 'memory_limit' | 'memory_peak' | 'oom_kills' |
      'pids' | 'pid_limit' | 'cpu_usage_us' | 'cpu_throttled_us' | 'cpu_cores' |
      'memory_high_events' | 'memory_max_events' | 'pid_limit_events', number>> & { network?: NetworkUsage }
    pool?: PoolStats
  }
}

export interface NamespaceInfo extends Workload {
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

export interface IdentityInfo extends Workload {
  node_id?: string
  unavailable?: boolean
  group?: string
  identity_hash: string
  namespace: string
  created_at: string
  last_seen_at?: string
}

export interface IdentityPage {
  partial?: boolean
  identities: IdentityInfo[]
  next?: string
}

export interface TaskInfo {
  node_id?: string
  job_id?: string
  policy_changed?: boolean
  id: string
  group?: string
  namespace: string
  identity_hash: string
  started_at: string
  finished_at?: string
  status: string
  termination_reason?: TerminationReason
  oom_killed?: boolean
  timed_out?: boolean
}

export interface AdmissionLimits {
  min_free_bytes: number
  min_free_inodes: number
  max_concurrency: number
  max_identity_concurrency: number
  max_queue: number
  retention_seconds: number
  sweep_interval_seconds: number
}

export interface VolumeStatus {
  available: boolean
  bytes_free: number
  bytes_total: number
  inodes_free: number
  inodes_total: number
  allocation_blocked: boolean
  reason?: string
}

export interface CleanupPreview {
  retention_seconds: number
  eligible: number
  active: number
  partial: boolean
}

export interface Settings {
  volume: VolumeStatus
  defaults: AdmissionLimits
  overrides: Partial<AdmissionLimits>
  effective: AdmissionLimits & GatewayStats & { running: number; queued: number; rejected: number; canceled: number; allocation_rejected: number }
}

export type PolicyField = 'max_identity_concurrency' | 'max_upload_bytes' | 'max_stdout_bytes'
  | 'max_timeout_seconds' | 'memory_high_bytes' | 'memory_max_bytes' | 'memory_swap_max_bytes'
  | 'cpu_millis' | 'cpu_weight' | 'pids_max'
  | 'max_session_idle_seconds' | 'max_session_lifetime_seconds'
  | 'network_mode' | 'network_ingress_bytes_per_second' | 'network_egress_bytes_per_second'
  | 'isolation_mode' | 'container_runtime' | 'idle_ttl_seconds'

export type PolicyPatch = Partial<Record<PolicyField, number | null>>
export type PolicyTarget = 'default' | { namespace: string } | { identityHash: string }

export interface ResourcePolicy {
  scope: 'default' | 'namespace' | 'identity'
  namespace?: string
  identity_hash?: string
  overrides: Partial<Record<PolicyField, number>>
  effective: Partial<Record<PolicyField, number>>
  sources: Partial<Record<PolicyField, 'gateway' | 'default' | 'namespace' | 'identity'>>
  kernel_available: boolean
  network_available: boolean
  usage?: NonNullable<Overview['node']>['container']
}

function policyPath(target: PolicyTarget): string {
  if (target === 'default') return '/admin/v1/policies/default'
  if (typeof target === 'object' && target && Object.keys(target).length === 1) {
    if ('identityHash' in target && /^[0-9a-f]{64}$/.test(target.identityHash)) {
      return '/admin/v1/identities/' + target.identityHash + '/policy'
    }
    if ('namespace' in target && /^[a-zA-Z0-9_.-]{1,128}$/.test(target.namespace) &&
        target.namespace !== '.' && target.namespace !== '..') {
      return '/admin/v1/namespaces/' + target.namespace + '/policy'
    }
  }
  throw new Error('expected a valid resource policy target')
}

export type SettingsPatch = { [K in keyof AdmissionLimits]?: number | null }

function monitorQuery(filters: Record<string, string | number | undefined>): string {
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries(filters)) {
    if (value !== undefined) params.set(key, String(value))
  }
  const encoded = params.toString()
  return encoded ? '?' + encoded : ''
}

function groupPath(name: string): string {
  if (!validScopeName(name)) throw new Error('invalid group name')
  return '/admin/v1/groups/' + encodeURIComponent(name)
}

function tokenPath(idOrName: string): string {
  if (!/^[a-zA-Z0-9_.-]{1,128}$/.test(idOrName) || idOrName === '.' || idOrName === '..') {
    throw new Error('invalid token id or space name')
  }
  return '/admin/v1/tokens/' + encodeURIComponent(idOrName)
}

/** A separate credential and connection endpoint for management requests. */
export class AdminClient extends HttpClient {
  constructor({ baseUrl, token, fetch }: AdminClientOptions) {
    if (!token?.trim()) throw new Error('management token required')
    super({ baseUrl, token, fetch })
  }

  openAPI(): Promise<Record<string, unknown>> {
    return this.json('GET', '/admin/v1/openapi.json')
  }

  getJoin(): Promise<JoinConfig> {
    return this.json('GET', '/admin/v1/cluster/join')
  }

  updateJoin(patch: Partial<Pick<JoinConfig, 'approval' | 'enabled'>>): Promise<JoinConfig> {
    return this.json('PATCH', '/admin/v1/cluster/join', patch)
  }

  revealJoin(): Promise<{ token_id: string; join_token: string }> {
    return this.json('POST', '/admin/v1/cluster/join/reveal')
  }

  rotateJoin(): Promise<JoinConfig> {
    return this.json('POST', '/admin/v1/cluster/join/rotate')
  }

  async listNodes(): Promise<NodeStatus[]> {
    return (await this.json<{ nodes: NodeStatus[] }>('GET', '/admin/v1/nodes')).nodes
  }

  approveNode(id: string): Promise<void> {
    return this.json('POST', nodePath(id) + '/approve')
  }

  drainNode(id: string): Promise<void> {
    return this.json('POST', nodePath(id) + '/drain')
  }

  resumeNode(id: string): Promise<void> {
    return this.json('POST', nodePath(id) + '/resume')
  }

  removeNode(id: string): Promise<void> {
    return this.json('DELETE', nodePath(id))
  }

  migrateWorkspaces(sourceNodeId: string, migration: WorkspaceMigration): Promise<WorkspaceMigrationResult> {
    nodePath(migration.target_node_id)
    return this.json('POST', nodePath(sourceNodeId) + '/migrate', migration)
  }

  group(name: string): GroupAdmin {
    return new GroupAdmin({ ...this.options, token: this.token }, name)
  }

  async listGroups(): Promise<GroupInfo[]> {
    return (await this.json<{ groups: GroupInfo[] }>('GET', '/admin/v1/groups')).groups
  }

  getGroup(name: string): Promise<GroupInfo> {
    return this.json('GET', groupPath(name))
  }

  createGroup(spec: GroupSpec): Promise<GroupInfo> {
    if (!spec?.name?.trim()) throw new Error('group name is required')
    return this.json('POST', '/admin/v1/groups', spec)
  }

  updateGroup(name: string, patch: GroupPatch): Promise<GroupInfo> {
    return this.json('PATCH', groupPath(name), patch)
  }

  deleteGroup(name: string): Promise<void> {
    return this.json('DELETE', groupPath(name))
  }

  async listTokens(): Promise<TokenInfo[]> {
    return (await this.json<{ tokens: TokenInfo[] }>('GET', '/admin/v1/tokens')).tokens
  }

  createToken(grant: TokenGrant): Promise<IssuedToken> {
    return this.json('POST', '/admin/v1/tokens', grant)
  }

  createSpaceToken(spec: SpaceSpec): Promise<IssuedToken> {
    if (!spec?.name?.trim()) throw new Error('space name is required')
    return this.json('POST', '/admin/v1/tokens', spec)
  }

  updateToken(idOrName: string, patch: TokenPatch): Promise<TokenInfo> {
    return this.json('PATCH', tokenPath(idOrName), patch)
  }

  updateSpaceToken(idOrName: string, patch: SpacePatch): Promise<TokenInfo> {
    return this.updateToken(idOrName, patch)
  }

  rotateToken(idOrName: string, options?: { graceSeconds?: number }): Promise<IssuedToken> {
    const body = options?.graceSeconds && options.graceSeconds > 0
      ? { grace_seconds: options.graceSeconds }
      : undefined
    return this.json('POST', tokenPath(idOrName) + '/rotate', body)
  }

  revokeToken(idOrName: string): Promise<void> {
    return this.json('DELETE', tokenPath(idOrName))
  }

  overview(namespace?: string, options?: { group?: string }): Promise<Overview> {
    return this.json('GET', '/admin/v1/overview' + monitorQuery({ group: options?.group, namespace }))
  }

  async listNamespaces(options?: { group?: string }): Promise<NamespaceInfo[]> {
    const result = await this.json<{ namespaces: NamespaceInfo[], partial?: boolean }>(
      'GET',
      '/admin/v1/namespaces' + monitorQuery({ group: options?.group }),
    )
    if (result.partial) throw new RunboxError(503, 'partial_result', 'one or more workers did not report')
    return result.namespaces
  }

  insights(options: { group?: string; namespace?: string; window?: 'today' | '1h' | '24h'; utcOffset?: number } = {}): Promise<Insights> {
    const { utcOffset, ...scope } = options
    return this.json('GET', '/admin/v1/insights' + monitorQuery({ ...scope, utc_offset: utcOffset }))
  }

  browseWorkspace(hash: string, options: { group?: string; namespace?: string; path?: string; offset?: number } = {}): Promise<{ entries: ListEntry[]; next?: number }> {
    if (!/^[0-9a-f]{64}$/.test(hash)) throw new Error('invalid workspace key')
    return this.json('GET', '/admin/v1/identities/' + hash + '/files' + monitorQuery(options))
  }

  private workspaceTextURL(hash: string, path: string, scope: { group?: string; namespace?: string }): string {
    if (!/^[0-9a-f]{64}$/.test(hash) || !path) throw new Error('invalid workspace key or file path')
    return '/admin/v1/identities/' + hash + '/text' + monitorQuery({ ...scope, path })
  }

  async readWorkspaceText(hash: string, path: string, scope: { group?: string; namespace?: string } = {}): Promise<string> {
    return (await this.json<{ content: string }>('GET', this.workspaceTextURL(hash, path, scope))).content
  }

  writeWorkspaceText(hash: string, path: string, content: string, scope: { group?: string; namespace?: string } = {}): Promise<void> {
    return this.json('PUT', this.workspaceTextURL(hash, path, scope), { content })
  }

  async manageWorkspaceFiles(hash: string, operation: FileOperation): Promise<{ path: string; error?: string }[]> {
    if (!/^[0-9a-f]{64}$/.test(hash)) throw new Error('invalid workspace key')
    const result = await this.json<{ results: { path: string; error?: string }[] }>('POST', '/admin/v1/identities/' + hash + '/files', operation)
    return result.results
  }

  async presignWorkspaceFile(hash: string, method: 'GET' | 'PUT', path: string): Promise<string> {
    if (!/^[0-9a-f]{64}$/.test(hash) || !path) throw new Error('invalid workspace key or file path')
    const { url } = await this.json<{ url: string }>('POST', '/admin/v1/identities/' + hash + '/transfers', { method, path })
    if (url.startsWith('/admin/v1/path?')) return this.baseUrl + url
    const worker = new URL(url)
    if (worker.protocol !== 'https:' || worker.pathname !== '/v1/path' || worker.username || worker.password || !worker.search || worker.hash) {
      throw new Error('invalid workspace transfer URL')
    }
    return worker.href
  }

  async uploadWorkspaceFile(hash: string, path: string, source: ByteStream | Uint8Array | Blob): Promise<UploadedFile> {
    const url = await this.presignWorkspaceFile(hash, 'PUT', path)
    const body = source instanceof Uint8Array || source instanceof Blob
      ? source : Readable.toWeb(Readable.from(chunksOf({ path, stream: source })))
    // Use only the one-time signature on the data connection.
    const response = await this.fetchImpl(url, {
      method: 'PUT', headers: { 'Content-Type': 'application/octet-stream' },
      body, duplex: 'half', redirect: 'error', credentials: 'omit',
    } as StreamInit)
    return this.parse<UploadedFile>(response)
  }

  async downloadWorkspaceFile(hash: string, path: string): Promise<ReadableStream<Uint8Array>> {
    const url = await this.presignWorkspaceFile(hash, 'GET', path)
    const response = await this.fetchImpl(url, { redirect: 'error', credentials: 'omit' })
    if (!response.ok) throw await toError(response)
    if (!response.body) throw new Error('missing workspace file stream')
    return response.body
  }

  listIdentities(options: { group?: string; namespace?: string; after?: string; limit?: number } = {}): Promise<IdentityPage> {
    return this.json('GET', '/admin/v1/identities' + monitorQuery(options))
  }

  async listTasks(namespace?: string, options?: { group?: string }): Promise<TaskInfo[]> {
    const url = '/admin/v1/tasks' + monitorQuery({ group: options?.group, namespace })
    const result = await this.json<{ tasks: TaskInfo[], partial?: boolean }>('GET', url)
    if (result.partial) throw new RunboxError(503, 'partial_result', 'one or more workers did not report')
    return result.tasks
  }

  stopTask(id: string): Promise<TaskInfo> {
    if (!/^(?:node_[a-zA-Z0-9_-]{1,123}\.[0-9a-f]{64}\.)?[a-f0-9]{32}$/.test(id)) throw new Error('invalid task id')
    return this.json('POST', '/admin/v1/tasks/' + id + '/stop')
  }

  getPolicy(target: PolicyTarget = 'default'): Promise<ResourcePolicy> {
    return this.json('GET', policyPath(target))
  }

  updatePolicy(target: PolicyTarget, patch: PolicyPatch): Promise<ResourcePolicy> {
    return this.json('PATCH', policyPath(target), patch)
  }

  previewCleanup(retentionSeconds: number): Promise<CleanupPreview> {
    return this.json('POST', '/admin/v1/settings/preview', { retention_seconds: retentionSeconds })
  }

  getSettings(): Promise<Settings> {
    return this.json('GET', '/admin/v1/settings')
  }

  updateSettings(patch: SettingsPatch): Promise<Settings> {
    return this.json('PATCH', '/admin/v1/settings', patch)
  }

  async listAudit(options?: { group?: string }): Promise<AuditEvent[]> {
    return (await this.json<{ events: AuditEvent[] }>('GET', '/admin/v1/audit' + monitorQuery({ group: options?.group }))).events
  }
}

export interface Mount {
  source: string
  target: string
  mode: 'directory' | 'children'
  readonly: true
  disabled?: boolean
}

export class GroupAdmin extends HttpClient {
  private readonly base: string
  readonly shared: SharedDirectory

  constructor(options: AdminClientOptions, name: string) {
    super(options)
    this.base = groupPath(name)
    this.shared = new SharedDirectory(options, name)
  }

  async listMounts(): Promise<Mount[]> {
    return (await this.json<{ mounts: Mount[] }>('GET', this.base + '/mounts')).mounts
  }

  ensureMount(rule: Pick<Mount, 'source' | 'target'> & Partial<Mount>): Promise<void> {
    return this.json('PUT', this.base + '/mounts', { mode: 'directory', ...rule, readonly: true })
  }

  deleteMount(target: string): Promise<void> {
    return this.json('DELETE', this.base + '/mounts?target=' + encodeURIComponent(target))
  }
}

export interface SharedOperation extends Omit<FileOperation, 'action'> {
  action: FileOperation['action'] | 'ensure_dir' | 'extract'
}

export class SharedDirectory extends HttpClient {
  private readonly base: string

  constructor(options: AdminClientOptions, name: string) {
    super(options)
    this.base = groupPath(name) + '/shared'
  }

  list(path = '', offset = 0): Promise<{ entries: ListEntry[]; next?: number }> {
    return this.json('GET', this.base + '?' + new URLSearchParams({ path, offset: String(offset) }))
  }

  async manage(op: SharedOperation): Promise<{ path: string; error?: string }[]> {
    return (await this.json<{ results: { path: string; error?: string }[] }>('POST', this.base, op)).results
  }

  private async single(action: SharedOperation['action'], path: string, destination?: string): Promise<void> {
    const [result] = await this.manage({ action, paths: [path], destination })
    if (!result || result.error) throw new RunboxError(409, result?.error ?? 'invalid_result', 'shared file operation failed')
  }

  ensureDir(path: string) { return this.single('ensure_dir', path) }
  mkdir(path: string) { return this.single('mkdir', path) }
  extract(archive: string, destination: string) { return this.single('extract', archive, destination) }
  remove(path: string) { return this.single('delete', path) }

  private file(path: string) { return this.base + '/file?path=' + encodeURIComponent(path) }

  async upload(path: string, source: ByteStream | Uint8Array | Blob): Promise<void> {
    const body = source instanceof Uint8Array || source instanceof Blob
      ? source : Readable.toWeb(Readable.from(chunksOf({ path, stream: source })))
    const response = await this.request(this.file(path), {
      method: 'PUT', headers: this.headers(undefined, { 'Content-Type': 'application/octet-stream' }),
      body, duplex: 'half', redirect: 'error',
    } as StreamInit)
    return this.parse<void>(response)
  }

  async download(path: string): Promise<ReadableStream<Uint8Array>> {
    const res = await this.request(this.file(path), { headers: this.headers(), redirect: 'error' })
    if (!res.ok) throw await toError(res)
    if (!res.body) throw new Error('missing response body')
    return res.body
  }

  writeText(path: string, content: string) { return this.upload(path, new TextEncoder().encode(content)) }
  async readText(path: string) { return new Response(await this.download(path)).text() }
}
