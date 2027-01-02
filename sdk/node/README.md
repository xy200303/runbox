# Runbox Node SDK

TypeScript client for [Runbox](https://runbox.xyun.dev), the lightweight sandbox
for agent commands and files. ESM only, typed, and built on `fetch` + Node
streams. Use the streaming methods to transfer files in bounded chunks.

```bash
npm install runbox-sdk
```

## Quick start

Use the v0.4.1 server for presigned file URLs. Existing v0.4.0 installations can keep their data volumes.

Use the same client for single hosts and clusters. With a token and an HTTPS Server origin,
the SDK checks `GET /v1/capabilities` on the first sandbox request and caches the result for one minute.
When `features.routes` is true, it resolves the assigned Worker and sends commands and files directly
to that host. Set `cluster: false` if your backend can reach only the Server.
Plain HTTP Worker routing requires `allowHttpCluster: true` and should be limited to trusted test networks.
Use `resolve()` on the backend to get the Worker endpoint. Keep the returned access token private.
Only bodyless reads can be retried after a route refresh. Coordinate parallel writes in the caller.

```ts
import { Client } from 'runbox-sdk'

const client = new Client({
  baseUrl: 'http://localhost:8099',
  token: process.env.RUNBOX_TOKEN,
  identity: 'user-42',
  namespace: 'team-a',
})

const result = await client.exec('python3 -c "print(6 * 7)"', { timeoutSeconds: 30 })
console.log(result.exit_code, result.stdout) // 0 42
```

Requests are stateless; the same client is safe to share across concurrent
calls, and any method accepts an `identity` override.

## Identity

A workspace request includes an identity and an optional namespace.

| Form | Value | Headers sent |
| --- | --- | --- |
| Single identity | `{ identity: 'user-42' }` | `X-Runbox-Identity` |
| Tenant + user | `{ namespace: 'team-a', identity: 'user-42' }` | `X-Runbox-Namespace` + `X-Runbox-Identity` |

`identityHeaders()` is exported if your own code needs to build the same
headers for a raw fetch.

## Run a command

```ts
const result = await client.exec('python3 analyze.py files/input.csv', {
  timeoutSeconds: 60,
  files: [{ path: 'files/input.csv', localPath: './input.csv' }],
})
```

Each `FileUpload` has a destination `path` and one source, `data` (bytes or string), `localPath`
(streamed from disk) or `stream` (an `AsyncIterable<Uint8Array>`, a web
`ReadableStream`, or a Node stream — for example `request` from an incoming
Express handler). The command reads the file at its specified workspace path.

Use `{ max_lines: 120, max_tokens: 2048 }` for a text page.
For a bounded WebSocket terminal, pass `{ max_output_lines: 120, max_output_tokens: 2048 }`
at startup. Live output continues. The exit preview keeps the most recent
text within both limits. Set `log_on_overflow: true` to save the terminal
transcript only on overflow. Tokens use `o200k_base`.

Pass `maxOutputLines`, `maxOutputTokens` or `outputLog` to bound inline output.
When a limit is exceeded, Runbox saves the complete output to a workspace log and
returns `log_path`, `output_lines`, `output_bytes` and `output_truncated`;
`outputLog` always saves the full output. The same options work for `execStream`,
`execSession` and `startJob`.

## Agent operations

Use the client from the quick start with a matching runner release.

```ts
await client.writeText('hello.py', 'print(42)\n')
const job = await client.startJob('python3 hello.py')
let offset = 0
for (;;) {
  const page = await client.jobOutput(job.id, { offset, wait_ms: 10000 })
  process.stdout.write(page.output)
  if (page.done) break
  offset = page.next_offset
}
const session = await client.connectMCP()
try {
  const result = await session.callTool({
    name: 'execute_command', arguments: { command: 'rg -n -- print hello.py' },
  })
  console.log(result.structuredContent)
} finally {
  await session.close()
}
```

See [protocols and methods](https://github.com/xy200303/runbox/blob/main/docs/agent-api.md) and the
[Node streaming and terminal examples](../../tests/integration/node_sdk.mjs).

## Files

```ts
const uploaded = await client.upload('notes.txt', 'hello')
await client.uploadStream('big.bin', createReadStream('./big.bin')) // any ByteStream
await client.uploadBatch([{ path: 'a.csv', localPath: './a.csv' }])
const entries = await client.list('out')
await client.deleteWorkspace() // keeps the identity and its UID
```

Downloads stream to a path, to a writable stream, or straight to the caller:

```ts
await client.downloadPath('out/report.csv', 'report.csv')
await client.downloadPathTo('out/report.csv', response)   // response: http.ServerResponse
await client.downloadArchive(['out', 'tmp'], 'artifacts.tar')
```

## Streaming and forwarding

`openPath` returns a `Readable`. `openPathStream` also returns the headers, so a
proxy can answer with the right status, length, type and filename:

```ts
const { stream, size, contentType, name } = await client.openPathStream('out/report.pdf', {
  range: req.headers.range,
})

res.writeHead(req.headers.range ? 206 : 200, {
  'Content-Type': contentType ?? 'application/octet-stream',
  ...(size !== null ? { 'Content-Length': String(size) } : {}),
  ...(name ? { 'Content-Disposition': `attachment; filename="${name}"` } : {}),
})

pipeline(stream, res, (error) => {
  if (error && error.code !== 'ERR_STREAM_PREMATURE_CLOSE') throw error
})
```

A whole directory as one tar stream:

```ts
const archive = await client.openArchive(['out', 'tmp/step2'])
res.writeHead(200, {
  'Content-Type': 'application/x-tar',
  'Content-Disposition': 'attachment; filename="artifacts.tar"',
})
pipeline(archive, res, () => {})
```

`pipeline` is what makes disconnects cheap: when the client goes away, the
destination errors, the source is destroyed, and the runner sees the closed
connection and stops copying.

## Health and limits

```ts
await client.health()
await client.ready()
await client.capabilities()          // limits and detected tooling
await client.waitReady(30_000)       // polls /ready
await client.metrics()               // Prometheus text
```

## Errors

Non-2xx responses throw `RunboxError` with `status`, `code` and `message`:

```ts
import { RunboxError } from 'runbox-sdk'

try {
  await client.exec('rm -rf out && echo gone')
} catch (error) {
  if (error instanceof RunboxError && error.code === 'quota_exceeded') {
    await client.deleteWorkspace()
  } else {
    throw error
  }
}
```

Common codes: `400` bad identity or path, `401` bad bearer token, `404` path
missing or owned by another identity, `409` `busy` / `quota_exceeded`, `413`
request too large.

## Requirements

Node 18 or newer (Node 20+ recommended: `fs.openAsBlob` is used for
file-backed uploads when available). Ships ESM with TypeScript types. Terminals use
`ws` and MCP uses `@modelcontextprotocol/sdk`.

## Stop a job across Workers

Use the Controller's management origin and a separate token with `monitor.read`
and `tasks.stop` for the target namespace. The example assumes `jobId` is
the job ID returned by the execution client for a job you intend to stop.
The management reference also includes the Worker and identity hash. Pass the
reference from the task list unchanged. On a standalone server the task ID
already matches the execution job ID.

```ts
import { AdminClient } from 'runbox-sdk'

const admin = new AdminClient({
  baseUrl: process.env.RUNBOX_ADMIN_URL!,
  token: process.env.RUNBOX_ADMIN_TOKEN!,
})
const task = (await admin.listTasks('acme')).find(row => row.job_id === jobId)
if (task?.status === 'running') await admin.stopTask(task.id)
```

When a Worker does not report, the task and namespace list methods signal
`partial_result`. The overview and paginated identity responses include a
partial flag. After an interrupted stop request, check the job status before
deciding whether to retry. Fetch job output directly from the execution client.

## Links

- API reference: [docs/api.md](https://github.com/xy200303/runbox/blob/main/docs/api.md)
- Deployment and hardening: [docs/deployment.md](https://github.com/xy200303/runbox/blob/main/docs/deployment.md)
- Changelog: [CHANGELOG.md](https://github.com/xy200303/runbox/blob/main/CHANGELOG.md)

### Resource policies

Use the management client with `policies.write` to set a per-identity upload limit
for the `acme` namespace. In a cluster, the response describes the saved policy.
Check the affected Workers for pending and failed policies before relying on it.

```ts
const target = { namespace: 'acme' }
const view = await admin.updatePolicy(target, { max_upload_bytes: 4 * 1024 * 1024 })
console.log(view.effective.max_upload_bytes, view.sources.max_upload_bytes)
// To restore inheritance, send { max_upload_bytes: null }.
```

## Browser uploads

On the trusted backend, use `Client` for sandbox operations and `AdminClient` for management. With a business client named `sandbox`, issue one signed URL using `await sandbox.presign({ method: 'PUT', path: 'in/report.pdf', max_bytes: 5242880, origin: 'https://app.example' })`. Return only the URL to the browser. Keep business and Worker credentials private. Send raw bytes with `Content-Type: application/octet-stream`. [View the request flow](https://runbox.xyun.dev/en/guide/transfers).
