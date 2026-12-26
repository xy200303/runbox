import { nodePath, origin, Routes } from './routes.js'
import type {
  IsolationTier,
  JoinConfig,
  NodeStatus,
  PoolStats,
  Route,
  WorkspaceMigration,
  WorkspaceMigrationResult,
} from './routes.js'
export type {
  IsolationTier,
  JoinConfig,
  NodeStatus,
  PoolStats,
  Route,
  WorkspaceMigration,
  WorkspaceMigrationResult,
} from './routes.js'
import { createReadStream, createWriteStream } from 'node:fs'
import { createHash, randomUUID } from 'node:crypto'
import { Readable } from 'node:stream'
import { pipeline } from 'node:stream/promises'
import { Terminal, query } from './operations.js'
import type { Edit, Job, JobOutput, RunEvent, TerminalOptions, TerminationReason, TextPage, TextRange } from './operations.js'
export { Terminal } from './operations.js'
export type * from './operations.js'

const VERSION = '0.6.5'
const NAMESPACE = /^[A-Za-z0-9._-]{1,128}$/
const IDENTIFIER = /^[\x21-\x7E]{1,256}$/

export const Isolation = {
  Shared: 'shared',
  Dedicated: 'dedicated',
  Ephemeral: 'ephemeral',
} as const

export const PolicyIsolation = {
  Shared: 0,
  Dedicated: 1,
  Ephemeral: 2,
} as const

export const PolicyRuntime = {
  Runc: 0,
  Runsc: 1,
} as const

export const GroupNetworkMode = {
  PublicOnly: 'public_only',
  None: 'none',
  Full: 'full',
} as const

export type GroupEgressMode = (typeof GroupNetworkMode)[keyof typeof GroupNetworkMode]

export const TokenRole = {
  Superadmin: 'superadmin',
  GroupAdmin: 'group_admin',
  GroupRunner: 'group_runner',
  GroupViewer: 'group_viewer',
} as const

export type BuiltinTokenRole = (typeof TokenRole)[keyof typeof TokenRole]

export interface Identity {
  identity: string
  namespace?: string
  group?: string
}

export interface ClientOptions {
  cluster?: boolean
  allowHttpCluster?: boolean
  baseUrl: string
  token?: string
  group?: string
  identity?: string
  namespace?: string
  isolation?: IsolationTier
  stateless?: boolean
  fetch?: typeof fetch
}

/** Any readable source the client can forward without buffering it first. */
export type ByteStream =
  | NodeJS.ReadableStream
  | ReadableStream<Uint8Array>
  | AsyncIterable<Uint8Array>

export interface FileUpload {
  path: string
  data?: Blob | Uint8Array | string
  localPath?: string
  /** An incoming request body, a stream from another service, or any async iterable. */
  stream?: ByteStream
  contentType?: string
}

/** A streamed download plus the headers needed to forward it unchanged. */
export interface PathStream {
  stream: Readable
  /** Content-Length from the runner, or null when it streams without one. */
  size: number | null
  contentType: string | null
  /** Filename parsed from Content-Disposition, or null. */
  name: string | null
}

export interface SessionOptions {
  idleTimeoutSeconds?: number
  lifetimeSeconds?: number
  identity?: Identity
}

export interface Session {
  id: string
  runtime: 'shell' | 'python' | 'node'
  status: 'idle' | 'running' | 'closed'
  started_at: string
  last_active_at: string
  expires_at: string
  idle_timeout_seconds: number
}

function sessionPath(id: string): string {
  if (typeof id !== 'string' || !/^[0-9a-f]{32}$/.test(id)) throw new TypeError('invalid session ID')
  return '/v1/sessions/' + id
}

export interface ExecOptions {
  skipOutputs?: boolean
  timeoutSeconds?: number
  files?: FileUpload[]
  secrets?: Record<string, string>
  identity?: Identity
}

export interface UploadOptions {
  identity?: Identity
}

export interface UploadedFile {
  path: string
  name: string
  size: number
}

export interface ExecResult {
  exit_code: number
  stdout: string
  files: UploadedFile[]
  duration_ms?: number
  queue_ms?: number
  termination_reason?: TerminationReason
  oom_killed?: boolean
  timed_out?: boolean
}

export interface ListEntry {
  name: string
  path: string
  size: number
  is_dir: boolean
  modified: string
}

export interface TransferRequest {
  method: 'GET' | 'PUT'
  path: string
  max_bytes: number
  origin?: string
  ttl_seconds?: number
}

export interface Transfer extends Pick<TransferRequest, 'method' | 'path' | 'max_bytes'> {
  token: string
  expires_at: string
}

type StreamInit = RequestInit & { duplex?: 'half' }

export class RunboxError extends Error {
  readonly status: number
  readonly code: string

  constructor(
    status: number, code: string, message: string,
    readonly completed: UploadedFile[] = [], readonly failedIndex?: number,
  ) {
    super(message)
    this.name = 'RunboxError'
    this.status = status
    this.code = code
  }
}

function validScopeName(value: string): boolean {
  return typeof value === 'string' && NAMESPACE.test(value) && value !== '.' && value !== '..'
}

export function identityHeaders(selector?: Identity, fallbackGroup?: string): Record<string, string> {
  const headers: Record<string, string> = {}
  if (selector !== undefined) {
    const { identity, namespace, group } = selector
    if (typeof identity !== 'string' || !IDENTIFIER.test(identity)) {
      throw new Error('identity must contain 1-256 visible ASCII characters')
    }
    headers['X-Runbox-Identity'] = identity
    if (namespace !== undefined) {
      if (!validScopeName(namespace)) {
        throw new Error('invalid namespace')
      }
      headers['X-Runbox-Namespace'] = namespace
    }
    const effGroup = group ?? fallbackGroup
    if (effGroup !== undefined) {
      if (!validScopeName(effGroup)) {
        throw new Error('invalid group')
      }
      headers['X-Runbox-Group'] = effGroup
    }
    return headers
  }
  if (fallbackGroup !== undefined) {
    if (!validScopeName(fallbackGroup)) {
      throw new Error('invalid group')
    }
    headers['X-Runbox-Group'] = fallbackGroup
  }
  return headers
}

export function canonicalKey(selector: Identity): string {
  identityHeaders(selector)
  const hash = createHash('sha256')
  if (selector.group !== undefined && selector.group !== 'default') {
    hash.update('group:').update(selector.group).update('\0')
  }
  if (selector.namespace !== undefined) hash.update(selector.namespace).update('\0')
  return hash.update(selector.identity).digest('hex')
}

class HttpClient {
  protected readonly options: ClientOptions
  protected readonly routes?: Routes
  protected readonly baseUrl: string
  protected readonly token: string
  protected readonly group?: string
  protected readonly identity?: Identity
  protected readonly isolation?: IsolationTier
  protected readonly stateless: boolean
  protected readonly allowHttpCluster: boolean
  protected readonly fetchImpl: typeof fetch

  constructor(options: ClientOptions) {
    this.options = options
    this.baseUrl = options.baseUrl.replace(/\/+$/, '')
    if (!/^https?:\/\//.test(this.baseUrl)) {
      throw new Error('baseUrl must be an absolute http(s) URL')
    }
    let isolation = options.isolation
    if (isolation !== undefined && isolation !== 'shared' && isolation !== 'dedicated' && isolation !== 'ephemeral') {
      throw new Error('isolation must be shared, dedicated or ephemeral')
    }
    const stateless = Boolean(options.stateless)
    if (stateless) {
      if (isolation !== undefined && isolation !== 'ephemeral') {
        throw new Error('stateless mode requires ephemeral isolation')
      }
      isolation = 'ephemeral'
    }
    this.isolation = isolation
    this.stateless = stateless
    this.allowHttpCluster = Boolean(options.allowHttpCluster)
    this.token = options.token ?? ''
    if (options.group !== undefined) {
      if (!validScopeName(options.group)) throw new Error('invalid group')
      this.group = options.group
    }
    if (options.identity !== undefined) {
      this.identity = { identity: options.identity, namespace: options.namespace, group: options.group }
      identityHeaders(this.identity)
    } else if (options.namespace !== undefined) {
      throw new Error('namespace requires an identity')
    }
    if (options.cluster) {
      if (!this.token.trim()) throw new Error('cluster requires a token')
      this.routes = new Routes(origin(this.baseUrl, this.allowHttpCluster), this.allowHttpCluster)
    }
    const send = options.fetch ?? globalThis.fetch
    this.fetchImpl = (url, init) => send(url, { ...init, redirect: 'error' })
  }

  protected headers(identity?: Identity, extra?: Record<string, string>): Headers {
    const headers = new Headers({
      Accept: 'application/json',
      'User-Agent': `runbox-node/${VERSION}`,
    })
    for (const [key, value] of Object.entries(identityHeaders(identity ?? this.identity, this.group))) {
      headers.set(key, value)
    }
    if (this.token) headers.set('Authorization', `Bearer ${this.token}`)
    for (const [key, value] of Object.entries(extra ?? {})) {
      headers.set(key, value)
    }
    return headers
  }

  protected url(path: string): string {
    return this.baseUrl + path
  }

  protected routeKey(identity: Identity): string {
    const base = canonicalKey(identity.group === undefined && this.group !== undefined ? { ...identity, group: this.group } : identity)
    return this.isolation ? `${base}:${this.isolation}` : base
  }

  protected async route(identity = this.identity): Promise<Route> {
    if (!identity || !this.routes) throw new Error('cluster mode and identity required')
    const hasPayload = Boolean(this.isolation || this.stateless)
    const body = hasPayload
      ? JSON.stringify({
          ...(this.isolation ? { isolation: this.isolation } : {}),
          ...(this.stateless ? { stateless: true } : {}),
        })
      : undefined
    return this.routes.resolve(
      this.routeKey(identity),
      async () => {
        const response = await this.fetchImpl(this.url('/v1/routes/resolve'), {
          method: 'POST',
          headers: this.headers(identity, hasPayload ? { 'Content-Type': 'application/json' } : undefined),
          body,
          signal: AbortSignal.timeout(15000),
        })
        return this.parse<Route>(response)
      },
      this.stateless,
    )
  }

  protected isSandboxPath(path: string): boolean {
    return path === '/mcp' || (path.startsWith('/v1/') && path !== '/v1/capabilities' && path !== '/v1/routes/resolve')
  }

  protected async target(path: string, headers: Headers) {
    if (!this.routes) {
      if (this.isSandboxPath(path)) {
        if (this.isolation) headers.set('X-Runbox-Isolation', this.isolation)
        if (this.stateless) headers.set('X-Runbox-Stateless', 'true')
      }
      return { url: this.url(path), headers }
    }
    const identity: Identity = {
      identity: headers.get('X-Runbox-Identity') ?? '',
      namespace: headers.get('X-Runbox-Namespace') ?? undefined,
      group: headers.get('X-Runbox-Group') ?? undefined,
    }
    const route = await this.route(identity)
    headers.delete('X-Runbox-Identity')
    headers.delete('X-Runbox-Namespace')
    headers.delete('X-Runbox-Group')
    headers.set('Authorization', 'Bearer ' + route.access_token)
    const uncached = this.stateless || route.one_shot || route.stateless
    return {
      url: route.endpoint + path,
      headers,
      key: uncached ? undefined : this.routeKey(identity),
      token: uncached ? undefined : route.access_token,
    }
  }

  protected async request(path: string, init: RequestInit): Promise<Response> {
    if (!this.routes || !this.isSandboxPath(path)) {
      if (!this.routes && this.isSandboxPath(path) && (this.isolation || this.stateless)) {
        const headers = new Headers(init.headers)
        if (this.isolation) headers.set('X-Runbox-Isolation', this.isolation)
        if (this.stateless) headers.set('X-Runbox-Stateless', 'true')
        return this.fetchImpl(this.url(path), { ...init, headers })
      }
      return this.fetchImpl(this.url(path), init)
    }
    for (let attempt = 0; ; attempt++) {
      const { url, headers, key, token } = await this.target(path, new Headers(init.headers))
      const replay = Boolean(key) && !attempt && !init.body && (init.method ?? 'GET') === 'GET'
      let response: Response
      try {
        response = await this.fetchImpl(url, { ...init, headers })
      } catch (error) {
        if (key && token) this.routes.forget(key, token)
        if (replay && !init.signal?.aborted) continue
        throw error
      }
      if (response.status !== 401 && response.status !== 503) return response
      if (key && token) this.routes.forget(key, token)
      if (!replay) return response
      await response.body?.cancel()
    }
  }

  protected async json<T>(method: string, path: string, body?: unknown, identity?: Identity): Promise<T> {
    const response = await this.request(path, {
      method,
      headers: this.headers(identity, body === undefined ? undefined : { 'Content-Type': 'application/json' }),
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    return this.parse<T>(response)
  }

  protected async text(path: string, identity?: Identity): Promise<string> {
    const response = await this.request(path, { headers: this.headers(identity) })
    if (!response.ok) throw await toError(response)
    return response.text()
  }

  protected async parse<T>(response: Response): Promise<T> {
    if (!response.ok) throw await toError(response)
    if (response.status === 204) return undefined as T
    return (await response.json()) as T
  }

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

export class Client extends HttpClient {
  /** Return a shallow client targeting the named business group. */
  withGroup(group: string): Client {
    if (!validScopeName(group)) throw new Error('invalid group')
    const clone = new Client({
      ...this.options,
      group,
    })
    return Object.assign(clone, { routes: this.routes })
  }

  /** Return a shallow client configured for a specific container isolation tier. */
  withIsolation(isolation: IsolationTier, options: { stateless?: boolean } = {}): Client {
    const clone = new Client({
      ...this.options,
      isolation,
      stateless: options.stateless ?? false,
    })
    return Object.assign(clone, { routes: this.routes })
  }

  /** Short-lived credentials for backends only. Never send access_token to browsers. */
  resolve(identity?: Identity): Promise<Route> {
    return this.route(identity)
  }

  health(): Promise<Record<string, unknown>> {
    return this.json('GET', '/health')
  }

  ready(): Promise<Record<string, unknown>> {
    return this.json('GET', '/ready')
  }

  capabilities(): Promise<Record<string, unknown>> {
    return this.json('GET', '/v1/capabilities')
  }

  metrics(identity?: Identity): Promise<string> {
    return this.text('/metrics', identity)
  }

  async waitReady(timeoutMs = 30_000, intervalMs = 500): Promise<Record<string, unknown>> {
    const deadline = Date.now() + timeoutMs
    let last: unknown
    for (;;) {
      try {
        return await this.ready()
      } catch (error) {
        last = error
        if (error instanceof RunboxError && error.status !== 503) throw error
      }
      if (Date.now() >= deadline) {
        throw new Error(`runner did not become ready in ${timeoutMs}ms`, { cause: last })
      }
      await new Promise((resolve) => setTimeout(resolve, intervalMs))
    }
  }

  async exec(command: string, options: ExecOptions = {}): Promise<ExecResult> {
    const timeout = options.timeoutSeconds ?? 60
    const files = options.files ?? []
    if (files.length === 0) {
      return this.json<ExecResult>('POST', '/v1/exec', {
        command,
        timeout_seconds: timeout,
        skip_outputs: options.skipOutputs,
        ...(options.secrets ? { secrets: options.secrets } : {}),
      }, options.identity)
    }
    const fields: Record<string, string> = { command, timeout_seconds: String(timeout) }
    if (options.skipOutputs) fields.skip_outputs = 'true'
    if (options.secrets && Object.keys(options.secrets).length > 0) {
      fields.secrets = JSON.stringify(options.secrets)
    }
    const multipart = multipartBody(fields, files, 'files')
    const response = await this.request('/v1/exec', {
      method: 'POST',
      headers: this.headers(options.identity, { 'Content-Type': multipart.contentType }),
      body: multipart.body,
      duplex: 'half',
    } as StreamInit)
    return this.parse<ExecResult>(response)
  }

  readText(path: string, range: TextRange = {}, identity?: Identity): Promise<TextPage> {
    return this.json('GET', '/v1/text?' + query({ ...range, path }), undefined, identity)
  }

  async writeText(path: string, content: string, identity?: Identity): Promise<void> {
    const response = await this.request('/v1/text?' + query({ path }), {
      method: 'PUT', headers: this.headers(identity, { 'Content-Type': 'text/plain; charset=utf-8' }),
      body: content,
    })
    await this.parse(response)
  }

  async editText(path: string, edits: Edit[], identity?: Identity): Promise<void> {
    await this.json('PATCH', '/v1/text?' + query({ path }), { edits }, identity)
  }

  applyPatch(diff: string, check = false, identity?: Identity): Promise<{ applied: boolean }> {
    return this.json('POST', '/v1/patch', { diff, check }, identity)
  }

  createTransfer(request: TransferRequest, identity?: Identity): Promise<Transfer> {
    return this.json('POST', '/v1/transfers', request, identity)
  }

  /** Return only the single-use upload or download URL for a browser. */
  async presign(request: TransferRequest, identity?: Identity): Promise<string> {
    const { url } = await this.json<{ url?: string }>('POST', '/v1/transfers', { ...request, presign: true }, identity)
    if (!this.routes && url?.startsWith('/v1/path?')) return this.url(url)
    if (!url?.startsWith('https://') && !(this.allowHttpCluster && url?.startsWith('http://'))) {
      throw new Error('missing or invalid Runbox presigned URL')
    }
    return url
  }

  createSession(runtime: Session['runtime'], options: SessionOptions = {}): Promise<Session> {
    return this.json('POST', '/v1/sessions', {
      runtime, idle_timeout_seconds: options.idleTimeoutSeconds, lifetime_seconds: options.lifetimeSeconds,
    }, options.identity)
  }

  async sessions(identity?: Identity): Promise<Session[]> {
    return (await this.json<{ sessions: Session[] }>('GET', '/v1/sessions', undefined, identity)).sessions
  }

  session(id: string, identity?: Identity): Promise<Session> {
    return this.json('GET', sessionPath(id), undefined, identity)
  }

  execSession(id: string, code: string, options: Pick<ExecOptions, 'timeoutSeconds' | 'secrets' | 'identity'> = {}): Promise<ExecResult> {
    return this.json('POST', sessionPath(id) + '/exec', {
      code,
      timeout_seconds: options.timeoutSeconds,
      ...(options.secrets ? { secrets: options.secrets } : {}),
    }, options.identity)
  }

  closeSession(id: string, identity?: Identity): Promise<Session> {
    return this.json('DELETE', sessionPath(id), undefined, identity)
  }

  startJob(command: string, options: Omit<ExecOptions, 'files' | 'skipOutputs'> = {}): Promise<Job> {
    return this.json('POST', '/v1/jobs', {
      command,
      timeout_seconds: options.timeoutSeconds,
      ...(options.secrets ? { secrets: options.secrets } : {}),
    }, options.identity)
  }

  async jobs(identity?: Identity): Promise<Job[]> {
    return (await this.json<{ jobs: Job[] }>('GET', '/v1/jobs', undefined, identity)).jobs
  }

  job(id: string, identity?: Identity): Promise<Job> {
    return this.json('GET', '/v1/jobs/' + encodeURIComponent(id), undefined, identity)
  }

  stopJob(id: string, identity?: Identity): Promise<Job> {
    return this.json('DELETE', '/v1/jobs/' + encodeURIComponent(id), undefined, identity)
  }

  jobOutput(id: string, options: { offset?: number; limit?: number; wait_ms?: number } = {}, identity?: Identity): Promise<JobOutput> {
    return this.json('GET', '/v1/jobs/' + encodeURIComponent(id) + '/output?' + query(options), undefined, identity)
  }

  async *execStream(command: string, options: Omit<ExecOptions, 'files'> & { signal?: AbortSignal } = {}): AsyncGenerator<RunEvent> {
    const response = await this.request('/v1/exec/stream', {
      method: 'POST', signal: options.signal,
      headers: this.headers(options.identity, { Accept: 'application/x-ndjson', 'Content-Type': 'application/json' }),
      body: JSON.stringify({
        command,
        timeout_seconds: options.timeoutSeconds,
        skip_outputs: options.skipOutputs,
        ...(options.secrets ? { secrets: options.secrets } : {}),
      }),
    })
    if (!response.ok) throw await toError(response)
    if (!response.body) throw new Error('Missing command stream')
    const reader = response.body.getReader()
    const decoder = new TextDecoder()
    let pending = ''
    try {
      for (;;) {
        const { done, value } = await reader.read()
        if (done) throw new Error('Stream ended without an exit or error event')
        pending += decoder.decode(value, { stream: true })
        let pos: number
        while ((pos = pending.indexOf('\n')) !== -1) {
          const event = JSON.parse(pending.slice(0, pos)) as RunEvent
          pending = pending.slice(pos + 1)
          yield event
          if (event.type === 'exit' || event.type === 'error') return
        }
      }
    } finally {
      await reader.cancel()
      reader.releaseLock()
    }
  }

  async openTerminal(options: TerminalOptions = {}, identity?: Identity): Promise<Terminal> {
    const { url, headers } = await this.target('/v1/terminal', this.headers(identity))
    return Terminal.open(url, headers, options)
  }

  async connectMCP(identity?: Identity) {
    const { Client: MCPClient } = await import('@modelcontextprotocol/sdk/client/index.js')
    const { StreamableHTTPClientTransport } = await import('@modelcontextprotocol/sdk/client/streamableHttp.js')
    const { url, headers } = await this.target('/mcp', this.headers(identity))
    headers.delete('Accept')
    const transport = new StreamableHTTPClientTransport(new URL(url), {
      requestInit: { headers, redirect: 'error' }, fetch: this.fetchImpl,
    })
    const client = new MCPClient({ name: 'runbox-node', version: VERSION })
    await client.connect(transport)
    return client
  }

  async upload(name: string, data: Uint8Array | string): Promise<UploadedFile> {
    return this.uploadStream(name, Readable.from([data]))
  }

  /**
   * Upload from a stream without writing it to disk first.
   *
   * Hand it an incoming request body (`request` in Express), a file stream, a
   * web `ReadableStream` or any async iterable. The request is framed with
   * `Transfer-Encoding: chunked` when the length is unknown.
   */
  async uploadStream(
    name: string,
    stream: ByteStream,
    options: UploadOptions = {},
  ): Promise<UploadedFile> {
    const body = Readable.toWeb(Readable.from(chunksOf({ path: name, stream })))
    const response = await this.request('/v1/path?' + new URLSearchParams({ path: name }), {
      method: 'PUT',
      headers: this.headers(options.identity, { 'Content-Type': 'application/octet-stream' }),
      body,
      redirect: 'error',
      duplex: 'half',
    } as StreamInit)
    return this.parse<UploadedFile>(response)
  }

  async uploadBatch(files: FileUpload[], identity?: Identity): Promise<UploadedFile[]> {
    if (files.length === 0) throw new Error('at least one file is required')
    const multipart = multipartBody({}, files, 'files')
    const response = await this.request('/v1/files/batch', {
      method: 'POST',
      headers: this.headers(identity, { 'Content-Type': multipart.contentType }),
      body: multipart.body,
      duplex: 'half',
    } as StreamInit)
    const payload = await this.parse<{ files: UploadedFile[] }>(response)
    return payload.files
  }

  async list(path = '', identity?: Identity): Promise<ListEntry[]> {
    const query = path ? `?path=${encodeURIComponent(path)}` : ''
    const payload = await this.json<{ entries: ListEntry[] }>('GET', `/v1/list${query}`, undefined, identity)
    return payload.entries
  }

  async deleteWorkspace(identity?: Identity): Promise<void> {
    await this.json('DELETE', '/v1/workspace', undefined, identity)
  }

  /** Open a workspace file as a Node stream. The caller must consume or destroy it. */
  async openPath(
    path: string,
    options: { identity?: Identity; range?: string } = {},
  ): Promise<Readable> {
    const { stream } = await this.openPathStream(path, options)
    return stream
  }

  /**
   * Open a workspace file together with the headers that describe it. Use this
   * when an HTTP handler forwards the body: set status, Content-Length,
   * Content-Type and Content-Disposition from the result instead of guessing.
   */
  async openPathStream(
    path: string,
    options: { identity?: Identity; range?: string } = {},
  ): Promise<PathStream> {
    const response = await this.request(`/v1/path?path=${encodeURIComponent(path)}`, {
      headers: this.headers(options.identity, options.range ? { Range: options.range } : undefined),
    })
    if (!response.ok) throw await toError(response)
    if (!response.body) throw new Error('runner returned an empty body')
    const length = response.headers.get('content-length')
    return {
      stream: Readable.fromWeb(response.body as never),
      size: length === null ? null : Number(length),
      contentType: response.headers.get('content-type'),
      name: filenameFromDisposition(response.headers.get('content-disposition')),
    }
  }

  /** Open several paths (or a directory) as a tar stream. */
  async openArchive(
    paths: string[],
    options: { identity?: Identity } = {},
  ): Promise<Readable> {
    if (paths.length === 0) throw new Error('at least one path is required')
    const query = paths.map((path) => `path=${encodeURIComponent(path)}`).join('&')
    const response = await this.request(`/v1/archive?${query}`, {
      headers: this.headers(options.identity),
    })
    if (!response.ok) throw await toError(response)
    if (!response.body) throw new Error('runner returned an empty body')
    return Readable.fromWeb(response.body as never)
  }

  async downloadPath(
    path: string,
    destination: string,
    options: { identity?: Identity; range?: string } = {},
  ): Promise<void> {
    const source = await this.openPath(path, options)
    await pipeline(source, createWriteStream(destination))
  }

  /** Download into an open writable stream instead of a path. */
  async downloadPathTo(
    path: string,
    destination: NodeJS.WritableStream,
    options: { identity?: Identity; range?: string } = {},
  ): Promise<void> {
    const source = await this.openPath(path, options)
    await pipeline(source, destination)
  }

  async downloadArchive(paths: string[], destination: string, identity?: Identity): Promise<void> {
    const source = await this.openArchive(paths, { identity })
    await pipeline(source, createWriteStream(destination))
  }

  /** Download a tar archive into an open writable stream. */
  async downloadArchiveTo(
    paths: string[],
    destination: NodeJS.WritableStream,
    identity?: Identity,
  ): Promise<void> {
    const source = await this.openArchive(paths, { identity })
    await pipeline(source, destination)
  }
}

function multipartBody(
  fields: Record<string, string>,
  files: FileUpload[],
  fileField: string,
): { body: ReadableStream<Uint8Array>; contentType: string } {
  const boundary = `----runbox${randomUUID().replace(/-/g, '')}`
  const encoder = new TextEncoder()

  async function* frames(): AsyncGenerator<Uint8Array> {
    const manifest = JSON.stringify(files.map(({ path }) => ({ path })))
    for (const [name, value] of Object.entries({ ...fields, manifest })) {
      yield encoder.encode(
        `--${boundary}\r\nContent-Disposition: form-data; name="${escapeName(name)}"\r\n\r\n${value}\r\n`,
      )
    }
    for (const file of files) {
      const contentType = file.contentType ?? 'application/octet-stream'
      if (/[\r\n]/.test(contentType)) throw new Error('invalid content type')
      yield encoder.encode(
        `--${boundary}\r\nContent-Disposition: form-data; name="${fileField}"; filename="blob"\r\nContent-Type: ${contentType}\r\n\r\n`,
      )
      for await (const chunk of chunksOf(file)) yield chunk
      yield encoder.encode('\r\n')
    }
    yield encoder.encode(`--${boundary}--\r\n`)
  }

  const body = Readable.toWeb(Readable.from(frames())) as ReadableStream<Uint8Array>
  return { body, contentType: `multipart/form-data; boundary=${boundary}` }
}

async function* chunksOf(file: FileUpload): AsyncGenerator<Uint8Array> {
  const given = [file.data !== undefined, file.localPath !== undefined, file.stream !== undefined]
  if (given.filter(Boolean).length !== 1) {
    throw new Error('file must have exactly one of data, localPath or stream')
  }
  if (file.data !== undefined) {
    if (file.data instanceof Blob) {
      yield new Uint8Array(await file.data.arrayBuffer())
      return
    }
    if (typeof file.data === 'string') {
      yield new TextEncoder().encode(file.data)
      return
    }
    yield file.data
    return
  }
  if (file.localPath !== undefined) {
    for await (const chunk of createReadStream(file.localPath)) yield toBytes(chunk)
    return
  }
  const stream = file.stream as ByteStream
  if (isWebStream(stream)) {
    const reader = stream.getReader()
    for (;;) {
      const { done, value } = await reader.read()
      if (done) return
      if (value) yield toBytes(value)
    }
  }
  for await (const chunk of stream as AsyncIterable<unknown>) yield toBytes(chunk)
}

function isWebStream(stream: unknown): stream is ReadableStream<Uint8Array> {
  return typeof (stream as ReadableStream).getReader === 'function'
}

function toBytes(chunk: unknown): Uint8Array {
  if (chunk instanceof Uint8Array) return chunk
  if (typeof chunk === 'string') return new TextEncoder().encode(chunk)
  throw new Error(`unsupported stream chunk: ${typeof chunk}`)
}

function escapeName(value: string): string {
  return value.replace(/\\/g, '_').replace(/"/g, '_').replace(/[\r\n]/g, '_')
}

function filenameFromDisposition(header: string | null): string | null {
  if (!header) return null
  const encoded = /filename\*=UTF-8''([^;]+)/i.exec(header)
  if (encoded) {
    try {
      return decodeURIComponent(encoded[1].trim())
    } catch {
      return encoded[1].trim()
    }
  }
  const plain = /filename="?([^";]+)"?/i.exec(header)
  return plain ? plain[1].trim() : null
}

async function toError(response: Response): Promise<RunboxError> {
  const text = await response.text()
  let code = `http_${response.status}`
  let message = text.trim()
  let completed: UploadedFile[] = []
  let failedIndex: number | undefined
  try {
    const payload = JSON.parse(text) as { code?: string; message?: string; completed?: UploadedFile[]; failed_index?: number }
    completed = payload.completed ?? []
    failedIndex = payload.failed_index
    code = payload.code ?? code
    message = payload.message ?? message
  } catch {
    // keep the raw body
  }
  if (!message || message.startsWith('<')) message = `HTTP ${response.status}`
  return new RunboxError(response.status, code, message.slice(0, 2048), completed, failedIndex)
}
