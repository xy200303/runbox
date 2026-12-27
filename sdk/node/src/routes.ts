import type { GatewayStats, AdmissionLimits, Overview, VolumeStatus } from './admin.js'

export type IsolationTier = 'shared' | 'dedicated' | 'ephemeral'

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

export interface WorkspaceMigration {
  target_node_id: string
  namespace?: string
  identity_hash?: string
}

export interface WorkspaceMigrationResult {
  source_node_id: string
  target_node_id: string
  moved: number
  bytes: number
}

export interface Route {
  node_id: string
  endpoint: string
  isolation?: IsolationTier
  one_shot?: boolean
  stateless?: boolean
  access_token: string
  expires_in: number
}

export interface JoinConfig {
  controller_url: string
  token_id: string
  approval: 'auto' | 'manual'
  enabled: boolean
  can_reveal: boolean
}

export interface NodeStatus {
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
  policy_pending: number
  policy_failed: number
  running: number
  queued: number
  volume?: VolumeStatus
  container?: NonNullable<Overview['node']>['container']
  applied?: AdmissionLimits
  schedulable?: boolean
  local?: boolean
  pool?: PoolStats
}

export function nodePath(id: string): string {
  if (!/^node_[a-zA-Z0-9_.-]{1,123}$/.test(id)) throw new Error('invalid node id')
  return '/admin/v1/nodes/' + id
}

export function origin(value: string, allowHttp = false): string {
  const pattern = allowHttp ? /^https?:\/\/[^\\/?#@\s]+$/ : /^https:\/\/[^\\/?#@\s]+$/
  if (typeof value !== 'string' || !pattern.test(value)) {
    throw new Error('expected an HTTPS origin')
  }
  const url = new URL(value)
  if (!url.hostname || url.port === '0' || value.endsWith(':')) throw new Error('invalid host')
  return url.origin
}

// Share only the lookup promise. Commands and streams never wait on each other.
export class Routes {
  private readonly entries = new Map<string, { refresh: number; route: Route }>()
  private readonly pending = new Map<string, Promise<Route>>()
  private probe?: Promise<boolean>
  private refresh = 0
  direct: boolean

  constructor(
    private readonly controller: string,
    private readonly allowHttp = false,
    private readonly forced = false,
  ) {
    this.direct = forced
  }

  observe(capabilities: Record<string, unknown>): void {
    if (this.forced) return
    const features = capabilities.features as Record<string, unknown> | undefined
    this.direct = features?.routes === true
    this.refresh = performance.now() + 60_000
    if (!this.direct) this.entries.clear()
  }

  async enabled(lookup: () => Promise<Record<string, unknown>>): Promise<boolean> {
    if (this.forced || performance.now() < this.refresh) return this.direct
    this.probe ??= lookup()
      .then((capabilities) => {
        this.observe(capabilities)
        return this.direct
      })
      .finally(() => { this.probe = undefined })
    return this.probe
  }

  private validate(route: Route): Route {
    const ttl = route.expires_in
    const endpointOrigin = origin(route.endpoint, this.allowHttp)
    const sameOriginOk = endpointOrigin === this.controller && typeof route.node_id === 'string' && route.node_id.startsWith('node_primary_')
    if (
      !route.node_id ||
      typeof route.access_token !== 'string' ||
      !/^\S+$/.test(route.access_token) ||
      !Number.isInteger(ttl) ||
      ttl <= 0 ||
      ttl > 86400 ||
      (endpointOrigin === this.controller && !sameOriginOk)
    ) {
      throw new Error('invalid cluster route')
    }
    return route
  }

  async resolve(key: string, lookup: () => Promise<Route>, bypassCache = false): Promise<Route> {
    if (bypassCache) {
      const route = this.validate(await lookup())
      return { ...route }
    }
    const start = performance.now()
    const cached = this.entries.get(key)
    if (cached && cached.refresh > start) return { ...cached.route }
    let pending = this.pending.get(key)
    const joined = Boolean(pending)
    if (!pending) {
      pending = lookup()
        .then((raw) => {
          const route = this.validate(raw)
          if (!route.one_shot && !route.stateless) {
            const ttl = route.expires_in
            const refresh = start + (ttl - Math.min(30, ttl / 5)) * 1000
            this.entries.set(key, { refresh, route })
            if (this.entries.size > 4096) this.entries.delete(this.entries.keys().next().value!)
          }
          return route
        })
        .finally(() => this.pending.delete(key))
      this.pending.set(key, pending)
    }
    const route = await pending
    if (joined && (route.one_shot || route.stateless)) return { ...this.validate(await lookup()) }
    return { ...route }
  }

  forget(key: string, token: string): void {
    if (this.entries.get(key)?.route.access_token === token) this.entries.delete(key)
  }
}
