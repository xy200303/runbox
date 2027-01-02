import { createWriteStream } from 'node:fs'
import { Readable } from 'node:stream'
import { pipeline } from 'node:stream/promises'
import type { IsolationTier, Route } from './routes.js'
import { HttpClient, RunboxError, toError, validScopeName, VERSION, type StreamInit } from './http.js'
import { chunksOf, filenameFromDisposition, multipartBody } from './multipart.js'
import type { Identity, ByteStream, FileUpload, PathStream, SessionOptions, Session, ExecOptions, UploadOptions, UploadedFile, ExecResult, ListEntry, TransferRequest, Transfer } from './types.js'
import { Terminal, query } from './operations.js'
import type { Edit, Job, JobOutput, RunEvent, TerminalOptions, TextPage, TextRange } from './operations.js'

function sessionPath(id: string): string {
  if (typeof id !== 'string' || !/^[0-9a-f]{32}$/.test(id)) throw new TypeError('invalid session ID')
  return '/v1/sessions/' + id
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
  async resolve(identity?: Identity): Promise<Route> {
    if (!(identity ?? this.identity) || !(await this.useWorker())) throw new Error('cluster mode and identity required')
    return this.route(identity)
  }

  health(): Promise<Record<string, unknown>> {
    return this.json('GET', '/health')
  }

  ready(): Promise<Record<string, unknown>> {
    return this.json('GET', '/ready')
  }

  async capabilities(): Promise<Record<string, unknown>> {
    const capabilities = await this.json<Record<string, unknown>>('GET', '/v1/capabilities')
    this.routes?.observe(capabilities)
    return capabilities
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
        ...(options.maxOutputLines ? { max_output_lines: options.maxOutputLines } : {}),
        ...(options.maxOutputTokens ? { max_output_tokens: options.maxOutputTokens } : {}),
        ...(options.outputLog ? { output_log: options.outputLog } : {}),
      }, options.identity)
    }
    const fields: Record<string, string> = { command, timeout_seconds: String(timeout) }
    if (options.skipOutputs) fields.skip_outputs = 'true'
    if (options.secrets && Object.keys(options.secrets).length > 0) {
      fields.secrets = JSON.stringify(options.secrets)
    }
    if (options.maxOutputLines) fields.max_output_lines = String(options.maxOutputLines)
    if (options.maxOutputTokens) fields.max_output_tokens = String(options.maxOutputTokens)
    if (options.outputLog) fields.output_log = options.outputLog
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
    if (!this.routes?.direct && url?.startsWith('/v1/path?')) return this.url(url)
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

  execSession(id: string, code: string, options: Pick<ExecOptions, 'timeoutSeconds' | 'secrets' | 'maxOutputLines' | 'maxOutputTokens' | 'outputLog' | 'identity'> = {}): Promise<ExecResult> {
    return this.json('POST', sessionPath(id) + '/exec', {
      code,
      timeout_seconds: options.timeoutSeconds,
      ...(options.secrets ? { secrets: options.secrets } : {}),
      ...(options.maxOutputLines ? { max_output_lines: options.maxOutputLines } : {}),
      ...(options.maxOutputTokens ? { max_output_tokens: options.maxOutputTokens } : {}),
      ...(options.outputLog ? { output_log: options.outputLog } : {}),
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
      ...(options.maxOutputLines ? { max_output_lines: options.maxOutputLines } : {}),
      ...(options.maxOutputTokens ? { max_output_tokens: options.maxOutputTokens } : {}),
      ...(options.outputLog ? { output_log: options.outputLog } : {}),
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
        ...(options.maxOutputLines ? { max_output_lines: options.maxOutputLines } : {}),
        ...(options.maxOutputTokens ? { max_output_tokens: options.maxOutputTokens } : {}),
        ...(options.outputLog ? { output_log: options.outputLog } : {}),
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
          if ((event.type as string) === 'heartbeat') continue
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
