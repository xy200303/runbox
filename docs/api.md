# HTTP API

For presigned URLs, use Runbox v0.4.1 and matching SDKs. Existing v0.4.0 volumes remain usable. Use Linux for workspace execution. The default business listener is on port 8099.

## Authentication and identity

Send these headers on standalone workspace requests or when calling `POST /v1/routes/resolve` on a Controller.

```http
Authorization: Bearer <RUNBOX_TOKEN>
X-Runbox-Identity: user-42
X-Runbox-Namespace: team-a
```

Omit the namespace for an unscoped workspace. Identity is 1–256 visible ASCII characters excluding spaces. Namespace is 1–128 ASCII letters, digits, dots, underscores and hyphens, excluding `.` and `..`. Both are case-sensitive. Never forward identity headers from an untrusted client. An authorized token rotation leaves the workspace unchanged.

In cluster mode the SDK caches the route. Data requests go directly to the Worker with only the short-lived bearer access token. Use `required_features` on resolution when placement depends on an optional tool. Only retry a mutation after confirming its outcome.

Responses carry `X-Request-Id`. Include it when reporting a problem; the same ID
appears in the runner log.

## Errors

HTTP endpoints report errors with a JSON body. Once streaming begins,
NDJSON and WebSocket sessions use an `error` event. MCP uses its own
tool error format. A typical HTTP error looks like this.

```json
{"code": "busy", "message": "runner is at capacity, try again shortly"}
```

| Status | Code | Meaning |
|---|---|---|
| 400 | `bad_request` | Missing/invalid field, path or identity. |
| 401 | `unauthorized` | Missing or invalid `Authorization: Bearer` token. |
| 403 | `forbidden` | The file belongs to another workspace. |
| 404 | `not_found` | File, directory or workspace entry does not exist. |
| 408 | `canceled` | The client canceled the request. |
| 409 | `busy` | All slots are occupied, or a job or terminal is keeping a workspace alive during a delete request. |
| 409 | `patch_failed` | Git could not apply the unified diff. |
| 409 | `timeout` | The command exceeded its timeout and was killed. |
| 409 | `uid_exhausted` | No free UID in the configured range; the pool spans `RUNBOX_UID_MIN`..`RUNBOX_UID_MAX` and a UID returns when its workspace is deleted or expires. |
| 409 | `no_match`, `ambiguous_match`, `overlapping_edits` | No changes applied. Read the affected lines and provide unique, disjoint matches. |
| 413 | `too_large` | Upload or request body exceeds the limit. |
| 415 | `unsupported_media_type` | Unsupported request content type. |
| 500 | `internal` | Unexpected failure. |

## GET /health

No authentication. Suitable for container probes.

```json
{
  "status": "healthy",
  "version": "v0.4.1",
  "uptime_seconds": 42
}
```

## GET /ready

No authentication. Checks that the data directories exist and that the state
directory is writable.

```json
{"status": "ready"}
```

A failed check returns `503` with `{"status": "not_ready", "message": "..."}`.
`/ready` is the endpoint to use for orchestrator readiness; `/health` is
liveness only.

## GET /metrics

Requires `Authorization: Bearer <RUNBOX_TOKEN>`. Returns
Prometheus text format (`text/plain; version=0.0.4`).

Labels are deliberately bounded to status classes and error reasons; identities
and paths never become labels.

| Metric | Type | Meaning |
|---|---|---|
| `runbox_requests_total` (label `status`) | counter | HTTP requests by status class |
| `runbox_exec_total` | counter | Commands accepted for execution |
| `runbox_exec_errors_total` (label `reason`) | counter | Failed executions by reason |
| `runbox_upload_bytes_total` | counter | Bytes actually read from uploads |
| `runbox_download_bytes_total` | counter | Bytes streamed to clients |
| `runbox_workspace_deletes_total` | counter | Workspaces deleted |
| `runbox_active_execs` | gauge | Commands currently running |
| `runbox_uptime_seconds` | gauge | Process uptime |
| `runbox_build_info{version="..."}` | gauge | Build information |

## GET /v1/capabilities

Use an authorized token to read `role`, `version`, `os`, `arch`, `limits` and `features`.
Capabilities reflect the serving instance. In a cluster, use placement requirements and the node inventory to select a Worker. Interpreter flags include `session_shell`, `session_python` and `session_node`.

## Text files

Runners with `features.text_api` support the following operations. All
requests use the usual bearer token and identity headers. Paths are relative
to that identity's workspace. Only regular UTF-8 files without NUL bytes
are accepted. Symlinks are rejected, including in parent directories.
The file size limit is the smaller of 2 MiB and `RUNBOX_MAX_UPLOAD_BYTES`.
For large or binary files use `GET /v1/path` with a byte range.

### GET /v1/text?path=src/main.py

`start_line` and `end_line` are one-based and inclusive. Omit them to read
from the beginning through EOF. Use `max_lines` and `max_tokens` to bound a
page. The first limit reached wins. Both default to zero (no caller limit).
Runbox counts `o200k_base` tokens locally. The server's byte ceiling still
protects memory. If even the first character exceeds the token budget,
increase `max_tokens` and retry the same offset after the 400 response.
Each request reads the current file independently.

```http
GET /v1/text?path=src/main.py&start_line=1&max_lines=1&max_tokens=32
```

For a file containing `x = 1\nx = 1\n` the response body is

```json
{"content":"x = 1\n","start_line":1,"end_line":1,"total_lines":2,"next_byte":6}
```

If `next_byte` is present, send it as the absolute, zero-based `offset` in
place of `start_line`. Keep the same `end_line` if supplied. Coordinate
concurrent writes in the caller if multiple pages must reflect the same content.
The token budget can end a page mid-line, always at a UTF-8 character
boundary. Concatenate the returned content without adding line breaks.

### PUT /v1/text?path=src/main.py

Send the complete file as `Content-Type: text/plain`. A single PUT creates
the file and missing parent directories (201) or replaces an existing regular
file (200). No prior read is needed. An empty body writes an empty file.

### PATCH /v1/text?path=src/main.py

Send `Content-Type: application/json`. Edits apply to the file as it exists
when the request executes. To edit only the second occurrence in the previous example, send

```json
{"edits":[{"start_line":2,"old_text":"x = 1","new_text":"x = 2"}]}
```

Supply 1–64 replacements. Each nonempty `old_text` must match exactly
once in the original content. Optional `start_line` restricts the start of
the match to that line. Matches can span multiple lines. Empty `new_text`
deletes the match. Order is immaterial and overlapping edits fail the
entire batch. The JSON body is limited to 4 MiB and `RUNBOX_MAX_REQUEST_BYTES`.

Both write methods return `{"path":"src/main.py"}`. Concurrent PUT requests
can all succeed. The last write applied wins. Callers manage ordering and
conflict resolution. Single files are published by atomic replacement. PATCH
preserves untouched bytes, including CRLF, and writes replacements as supplied.

## POST /v1/exec

Run one command in the caller's workspace. Two request encodings are accepted.

### JSON

```http
POST /v1/exec
Content-Type: application/json

{
  "command": "python3 analyze.py files/input.csv",
  "timeout_seconds": 60
}
```

- `command` (required) is passed to `/bin/sh -c` on Linux and is limited to
  `RUNBOX_MAX_COMMAND_BYTES`.
- `timeout_seconds` is optional; `0`/absent uses `RUNBOX_DEFAULT_TIMEOUT` and
  values above `RUNBOX_MAX_TIMEOUT` are clamped.
- Files are referenced by workspace-relative path, for example `files/input.csv`.
- `max_output_lines` and `max_output_tokens` are optional inline output budgets.
  When either is exceeded, Runbox saves the complete secret-scrubbed output to a
  workspace log and returns `log_path`, `output_lines`, `output_bytes` and
  `output_truncated`. Tokens use the same `o200k_base` encoding as text
  reads. The preview starts at the beginning of the output and contains no
  truncation marker. `RUNBOX_MAX_STDOUT_BYTES` and resource policies remain
  independent safety ceilings.
- `output_log` is an optional workspace-relative path. When set, Runbox always
  saves the complete output there, even below the inline limit. Without it, a
  log is created only after a limit is exceeded.

### Multipart

Send `command` and optional `timeout_seconds`, `skip_outputs`,
`max_output_lines`, `max_output_tokens` or `output_log` before the file parts.
Follow the ordered manifest format below. A failed upload prevents command launch.
Set `skip_outputs` to true for an execution that only needs stdout and exit status.

### Response

```json
{
  "exit_code": 0,
  "stdout": "hello\n",
  "files": [
    {"name": "report.csv", "path": "out/report.csv", "size": 1280}
  ],
  "duration_ms": 321
}
```

- HTTP 200 means the command ran, **not** that it succeeded. Inspect `exit_code`.
- `stdout` contains stdout, then stderr when stderr is non-empty. Long output is
  truncated in the middle with a marker; the head and tail are preserved.
  With output options active, the inline preview and log merge both streams in
  arrival order.
- When output options are used, the response also carries `log_path`,
  `output_lines`, `output_bytes`, `output_truncated` and `log_truncated`.
  Generated logs use `.logs/exec_<id>.log`; `log_truncated` reports that a log
  hit the `RUNBOX_MAX_OUTPUT_BYTES` cap. Failures after a spill include the same
  fields. Logs are ordinary workspace files; callers should hide and expire
  them if they expose a workspace browser.
- `files` are regular files under `out/` touched during this call, with
  workspace-relative paths (`out/report.csv`, `out/sub/chart.png`). Symlinks are
  skipped. The list is bounded by `RUNBOX_MAX_OUTPUT_FILES` and
  `RUNBOX_MAX_OUTPUT_BYTES`.
- An empty result is `[]`, not `null`.

### Failure semantics

| Situation | Result |
|---|---|
| Non-zero exit | 200 with `exit_code != 0` |
| Timeout | 409 `timeout` after killing the process group |
| Concurrency full | 409 `busy` when the queue is full or disabled |
| Client disconnect | 408 `canceled`; the process group is killed |

## PUT /v1/path?path=project/input.csv

Send `application/octet-stream`. Parent directories are created under the workspace UID. The response contains the relative path and byte count. New files return 201 and replacements return 200.

```bash
curl -fsS "http://localhost:8099/v1/path?path=project/input.csv" \
  -H "Authorization: Bearer $RUNBOX_TOKEN" -H "X-Runbox-Identity: alice" \
  -H "Content-Type: application/octet-stream" -T input.csv
```

## POST /v1/files/batch

Use multipart. The manifest selects unique paths and must precede the ordered `files` parts. The server commits each file separately. A failure leaves earlier commits intact.

```bash
curl -fsS http://localhost:8099/v1/files/batch \
  -H "Authorization: Bearer $RUNBOX_TOKEN" -H "X-Runbox-Identity: alice" \
  -F 'manifest=[{"path":"a/input.csv"},{"path":"b/input.csv"}]' \
  -F 'files=@first.csv' -F 'files=@second.csv'
```

## POST /v1/transfers

A trusted backend authorizes one upload or download. Use the normal business credentials and identity, or let the cluster SDK call the assigned Worker with its access JWT. Pass `presign: true` for a URL. Check `features.presigned_urls` on the data node when using mixed versions.

```json
{"method":"PUT","path":"project/report.tex","max_bytes":1048576,"origin":"https://app.example","ttl_seconds":60,"presign":true}
```

The 201 response has `url`, `expires_at`, `method`, `path` and `max_bytes`. A Worker uses its configured HTTPS origin. A standalone server returns a relative path. The SDK resolves it against the configured base URL. HTTP integrations should use their trusted public origin. Send only the resulting URL to the browser.

- Send the raw body with `Content-Type: application/octet-stream` for PUT. Use GET for downloads. Omit Authorization, cookies and identity headers. Preserve the path, id, expiry and signature query parameters.
- The signature binds the method, endpoint, origin and query. The one-use grant binds the identity, volume, parent authorization, file path and maximum size. Set the exact HTTPS origin of the webpage for cross-origin fetch. Omit it only for requests without Origin.
- Expiry defaults to 60 seconds, capped at 300 seconds and the parent grant. OPTIONS does not consume the grant. Obtain a new URL after failure, interruption or issuer restart. Never log signed query strings.
- Existing clients that omit `presign` receive `token` in place of `url`. Use that one-use bearer with `/v1/path?path=project/report.tex`. Never send a business token or Worker JWT to the browser.

See the [browser flow and examples](https://runbox.xyun.dev/en/guide/transfers).

## GET /v1/path?path=out/report.csv

Use an exact UTF-8 relative path with forward slashes. Empty segments, `.`,
`..`, backslashes, drive prefixes, control characters and absolute paths are
invalid. Download regular files only. Links and mount crossings are rejected.

The response is `application/octet-stream` with a `Content-Disposition`
header. Range and HEAD requests are supported: send `Range: bytes=0-1023` to
receive `206 Partial Content`, or use `HEAD` to fetch headers without the body.

## DELETE /v1/path?path=out/report.csv

Delete the selected file or directory within the workspace. This operation runs under the workspace UID.

```bash
curl -fsS -X DELETE -H "Authorization: Bearer $RUNBOX_TOKEN" \
  -H "X-Runbox-Identity: team-a.user-42" \
  "http://localhost:8099/v1/path?path=out"
```

- accepts the same normalized paths as `GET`; `..` and absolute paths are
  rejected;
- the workspace root itself is refused (`400`), use `DELETE /v1/workspace`;
- another identity's path returns `404`, exactly like `GET`;
- returns `{"deleted":true}`.

## GET /v1/list?path=out

List one directory level. `path` is optional; an empty value lists the
workspace root.

```json
{
  "entries": [
    {
      "name": "report.csv",
      "path": "out/report.csv",
      "size": 1280,
      "is_dir": false,
      "modified": "2026-10-31T02:11:07Z"
    }
  ]
}
```

## GET /v1/archive?path=out&path=tmp/step.txt

Download files or directories as one tar stream, relative to the caller's
workspace. A directory is walked recursively; symlinks are skipped. The
archive is bounded by `RUNBOX_MAX_BATCH_FILES` and `RUNBOX_MAX_BATCH_BYTES`.

```bash
curl -fsS -H "Authorization: Bearer $RUNBOX_TOKEN" \
  -H "X-Runbox-Identity: team-a.user-42" \
  "http://localhost:8099/v1/archive?path=out" -o artifacts.tar
```

The response is `application/x-tar` with
`Content-Disposition: attachment; filename="runbox-files.tar"`. This is the
batch download path for intermediate files; no extra identifiers are required.

## DELETE /v1/workspace

Stop active jobs and terminals first. Deletion returns `409 busy` while they run.
A successful call removes the workspace and job history and releases the UID. Any process the
identity left behind is killed first, so the recycled UID cannot inherit it.
The identity is recreated with a fresh UID on the next call.

```json
{"deleted": true}
```

## Sessions and protocols

See [agent protocols and SDKs](agent-api.md) for `/v1/sessions`, `/v1/jobs`, NDJSON,
the WebSocket terminal, Git patches and MCP Streamable HTTP.

## Limits and concurrency

- Commands, transfers and sessions share the gateway. Concurrency is unlimited by default. Set positive node or identity budgets for bounded execution, and `RUNBOX_MAX_QUEUE` for optional waiting.
- `RUNBOX_MAX_REQUEST_BYTES` covers the complete body. Per-request file, output and execution limits still apply. Place hard disk limits on the volume.
- Applications coordinate overlapping writes and assign distinct output paths for concurrent jobs.

## Management API

Use an admin token on the separate management listener. `GET /admin/v1/openapi.json` describes the routes enabled for this role. The Admin UI uses the same API. See [operations](https://runbox.xyun.dev/en/guide/operations) and [cluster routing](https://runbox.xyun.dev/en/guide/cluster).

## Versioning

This page describes the only contract. Breaking changes are recorded in the
changelog and require the client and server to move together; the HTTP API does
not negotiate versions.
