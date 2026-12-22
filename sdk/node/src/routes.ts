import type { GatewayStats, AdmissionLimits, Overview, VolumeStatus } from './index.js'

export interface Route {
  node_id: string
  endpoint: string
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
  restore_until?: string
  assignments: number
  policy_pending: number
  policy_failed: number
  running: number
  queued: number
  volume?: VolumeStatus
  container?: NonNullable<Overview['node']>['container']
  applied?: AdmissionLimits
}

export function nodePath(id: string): string {
  if (!/^node_[a-zA-Z0-9_.-]{1,123}$/.test(id)) throw new Error('invalid node id')
  return '/admin/v1/nodes/' + id
}

export function origin(value: string): string {
  if (typeof value !== 'string' || !/^https:\/\/[^\\/?#@\s]+$/.test(value)) {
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

  constructor(private readonly controller: string) {}

  async resolve(key: string, lookup: () => Promise<Route>): Promise<Route> {
    const start = performance.now()
    const cached = this.entries.get(key)
    if (cached && cached.refresh > start) return { ...cached.route }
    let pending = this.pending.get(key)
    if (!pending) {
      pending = lookup().then(route => {
        const ttl = route.expires_in
        if (!route.node_id || typeof route.access_token !== 'string' || !/^\S+$/.test(route.access_token) ||
            !Number.isInteger(ttl) || ttl <= 0 || ttl > 86400 || origin(route.endpoint) === this.controller) {
          throw new Error('invalid cluster route')
        }
        const refresh = start + (ttl - Math.min(30, ttl / 5)) * 1000
        this.entries.set(key, { refresh, route })
        if (this.entries.size > 4096) this.entries.delete(this.entries.keys().next().value!)
        return route
      }).finally(() => this.pending.delete(key))
      this.pending.set(key, pending)
    }
    return { ...await pending }
  }

  forget(key: string, token: string): void {
    if (this.entries.get(key)?.route.access_token === token) this.entries.delete(key)
  }
}
