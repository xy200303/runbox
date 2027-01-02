import { createHash } from 'node:crypto'
import { origin, Routes } from './routes.js'
import type { IsolationTier, Route } from './routes.js'
import type { ClientOptions, Identity, UploadedFile } from './types.js'

export const VERSION = '0.6.18'
const NAMESPACE = /^[A-Za-z0-9._-]{1,128}$/
const IDENTIFIER = /^[\x21-\x7E]{1,256}$/

export type StreamInit = RequestInit & { duplex?: 'half' }

export class RunboxError extends Error {
  readonly status: number
  readonly code: string

  constructor(
    status: number, code: string, message: string,
    readonly completed: UploadedFile[] = [], readonly failedIndex?: number,
    readonly logPath?: string, readonly outputLines = 0, readonly outputBytes = 0,
    readonly outputTruncated = false, readonly logTruncated = false,
  ) {
    super(message)
    this.name = 'RunboxError'
    this.status = status
    this.code = code
  }
}

export function validScopeName(value: string): boolean {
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

export class HttpClient {
  protected readonly options: ClientOptions
  protected readonly routes?: Routes
  protected readonly baseUrl: string
  protected readonly token: string
  protected readonly defaultGroup?: string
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
      this.defaultGroup = options.group
    }
    if (options.identity !== undefined) {
      this.identity = { identity: options.identity, namespace: options.namespace, group: options.group }
      identityHeaders(this.identity)
    } else if (options.namespace !== undefined) {
      throw new Error('namespace requires an identity')
    }
    if (options.cluster && !this.token.trim()) throw new Error('cluster requires a token')
    if (options.cluster !== false && this.token.trim()) {
      try {
        const controller = origin(this.baseUrl, this.allowHttpCluster)
        this.routes = new Routes(controller, this.allowHttpCluster, options.cluster)
      } catch (error) {
        // Plain HTTP and path-prefixed gateways still support Server requests.
        if (options.cluster) throw error
      }
    }
    const send = options.fetch ?? globalThis.fetch
    this.fetchImpl = (url, init) => send(url, { ...init, redirect: 'error' })
  }

  protected headers(identity?: Identity, extra?: Record<string, string>): Headers {
    const headers = new Headers({
      Accept: 'application/json',
      'User-Agent': `runbox-node/${VERSION}`,
    })
    for (const [key, value] of Object.entries(identityHeaders(identity ?? this.identity, this.defaultGroup))) {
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
    const base = canonicalKey(identity.group === undefined && this.defaultGroup !== undefined ? { ...identity, group: this.defaultGroup } : identity)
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
      this.stateless || this.isolation === 'ephemeral',
    )
  }

  protected isSandboxPath(path: string): boolean {
    return path === '/mcp' || (path.startsWith('/v1/') && path !== '/v1/capabilities' && path !== '/v1/routes/resolve')
  }

  protected async useWorker(): Promise<boolean> {
    if (!this.routes) return false
    return this.routes.enabled(async () => {
      const response = await this.fetchImpl(this.url('/v1/capabilities'), {
        method: 'GET', headers: this.headers(), signal: AbortSignal.timeout(15_000),
      })
      if (response.status === 404 || response.status === 405) {
        await response.body?.cancel()
        return {}
      }
      return this.parse<Record<string, unknown>>(response)
    })
  }

  protected async target(path: string, headers: Headers) {
    if (!(await this.useWorker())) {
      if (this.isolation) headers.set('X-Runbox-Isolation', this.isolation)
      if (this.stateless) headers.set('X-Runbox-Stateless', 'true')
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
    const uncached = this.stateless || this.isolation === 'ephemeral' || route.one_shot || route.stateless
    return {
      url: route.endpoint + path,
      headers,
      key: uncached ? undefined : this.routeKey(identity),
      token: uncached ? undefined : route.access_token,
    }
  }

  protected async request(path: string, init: RequestInit): Promise<Response> {
    if (!this.isSandboxPath(path)) {
      return this.fetchImpl(this.url(path), init)
    }
    for (let attempt = 0; ; attempt++) {
      const { url, headers, key, token } = await this.target(path, new Headers(init.headers))
      const replay = Boolean(key) && !attempt && !init.body && (init.method ?? 'GET') === 'GET'
      let response: Response
      try {
        response = await this.fetchImpl(url, { ...init, headers })
      } catch (error) {
        if (key && token) this.routes?.forget(key, token)
        if (replay && !init.signal?.aborted) continue
        throw error
      }
      if (response.status !== 401 && response.status !== 503) return response
      if (key && token) this.routes?.forget(key, token)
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
    const text = await response.text()
    if (!text.trim()) return undefined as T
    const payload = JSON.parse(text) as unknown
    // Long requests may commit 200 before they finish and then report a failure as {"error":{...},"status":N}.
    if (payload && typeof payload === 'object' && !Array.isArray(payload)) {
      const { error, status } = payload as { error?: unknown; status?: unknown }
      if (error && typeof error === 'object' && typeof status === 'number' && status > 0) {
        const {
          code, message, completed, failed_index: failedIndex, log_path: logPath,
          output_lines: outputLines, output_bytes: outputBytes,
          output_truncated: outputTruncated, log_truncated: logTruncated,
        } = error as {
          code?: string; message?: string; completed?: UploadedFile[]; failed_index?: number
          log_path?: string; output_lines?: number; output_bytes?: number
          output_truncated?: boolean; log_truncated?: boolean
        }
        throw new RunboxError(
          status, code ?? `http_${status}`, (message || `HTTP ${status}`).slice(0, 2048),
          completed ?? [], failedIndex, logPath, outputLines ?? 0, outputBytes ?? 0,
          Boolean(outputTruncated), Boolean(logTruncated),
        )
      }
    }
    return payload as T
  }

}

export async function toError(response: Response): Promise<RunboxError> {
  const text = await response.text()
  let code = `http_${response.status}`
  let message = text.trim()
  let completed: UploadedFile[] = []
  let failedIndex: number | undefined
  let logPath: string | undefined
  let outputLines = 0
  let outputBytes = 0
  let outputTruncated = false
  let logTruncated = false
  try {
    const payload = JSON.parse(text) as {
      code?: string; message?: string; completed?: UploadedFile[]; failed_index?: number
      log_path?: string; output_lines?: number; output_bytes?: number
      output_truncated?: boolean; log_truncated?: boolean
    }
    completed = payload.completed ?? []
    failedIndex = payload.failed_index
    logPath = payload.log_path
    outputLines = payload.output_lines ?? 0
    outputBytes = payload.output_bytes ?? 0
    outputTruncated = Boolean(payload.output_truncated)
    logTruncated = Boolean(payload.log_truncated)
    code = payload.code ?? code
    message = payload.message ?? message
  } catch {
    // keep the raw body
  }
  if (!message || message.startsWith('<')) message = `HTTP ${response.status}`
  return new RunboxError(
    response.status, code, message.slice(0, 2048), completed, failedIndex,
    logPath, outputLines, outputBytes, outputTruncated, logTruncated,
  )
}
