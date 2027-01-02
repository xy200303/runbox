# Agent protocols and SDKs

Use matching releases for the runner and SDKs. Use `GET /v1/capabilities`
to check `features.text_api`, `token_limits`, `apply_patch`, `jobs`, `exec_stream`,
`terminal` and `mcp`. Earlier images may lack these endpoints.

All examples assume the [normal authentication and identity headers](api.md#authentication-and-identity).
Use one client per identity or the SDK's explicit identity override. A
trusted application chooses the caller identity. Store each business token on the backend and restrict its namespace grants.

| Operation | HTTP endpoint | Go | Python | Node |
|---|---|---|---|---|
| [Read UTF-8](api.md#text-files) | `GET /v1/text` | `ReadText` | `read_text` | `readText` |
| Write or replace | `PUT /v1/text` | `WriteText` | `write_text` | `writeText` |
| Edit original text | `PATCH /v1/text` | `EditText` | `edit_text` | `editText` |
| Check or apply a diff | `POST /v1/patch` | `ApplyPatch` | `apply_patch` | `applyPatch` |
| Execute once | `POST /v1/exec` | `Run` | `exec` | `exec` |
| Stream an execution | `POST /v1/exec/stream` | `Stream` | `exec_stream` | `execStream` |
| Start a job | `POST /v1/jobs` | `StartJob` | `start_job` | `startJob` |
| List jobs | `GET /v1/jobs` | `Jobs` | `jobs` | `jobs` |
| Inspect one | `GET /v1/jobs/{id}` | `Job` | `job` | `job` |
| Read new output | `GET /v1/jobs/{id}/output` | `JobOutput` | `job_output` | `jobOutput` |
| Stop a job | `DELETE /v1/jobs/{id}` | `StopJob` | `stop_job` | `stopJob` |
| Interactive terminal | `GET /v1/terminal` with WebSocket upgrade | `OpenTerminal` | `terminal` | `openTerminal` |
| MCP Streamable HTTP | `/mcp` | `ConnectMCP` | `mcp` | `connectMCP` |

## Reusable interpreters

| Operation | HTTP | Go | Python | Node |
|---|---|---|---|---|
| Start | `POST /v1/sessions` | `CreateSession` | `create_session` | `createSession` |
| List | `GET /v1/sessions` | `Sessions` | `sessions` | `sessions` |
| Inspect | `GET /v1/sessions/{id}` | `Session` | `session` | `session` |
| Run code | `POST /v1/sessions/{id}/exec` | `ExecSession` | `exec_session` | `execSession` |
| Close | `DELETE /v1/sessions/{id}` | `CloseSession` | `close_session` | `closeSession` |

Start with `{"runtime":"python","idle_timeout_seconds":30,"lifetime_seconds":120}`.
Choose `shell`, `python` or `node` when the corresponding `session_*` feature is available.
Each exec takes `{"code":"print(6*7)","timeout_seconds":10}`. Print results explicitly.
Standard output and error share one bounded stream. One interpreter processes one snippet
at a time, holds a gateway slot while alive and ends on timeout or shutdown. Use independent
interpreters for parallel work. All operations require execute permission on the same identity.
Session code also accepts the output options below.

## Streaming execution

Send `{"command":"echo start; sleep 2; echo end","timeout_seconds":10}`
as JSON to `POST /v1/exec/stream`. The response is newline-delimited JSON
(`application/x-ndjson`). Read each line as it arrives. Disable proxy
buffering. Each data record contains a chunk, which may span or split lines.

```jsonl
{"type":"stdout","data":"start\n"}
{"type":"stdout","data":"end\n"}
{"type":"exit","result":{"exit_code":0,"stdout":"","files":[],"duration_ms":2003}}
```

`stderr` has the same shape as `stdout`. On failure the last event can be
`{"type":"error","error":{"code":"timeout","message":"..."}}`. Go returns the
final result or error from `Stream`. Python and Node yield the final event.
Closing the stream cancels the command. The original `POST /v1/exec` still
accepts attachments, combines output, and returns one result at completion.

## Long-running calls

Runbox does not end a call because it is slow or quiet. The command timeout
you request is the only execution limit, and it is reported as a result.

- `POST /v1/exec/stream` sends its `200` headers before the command starts.
  When the command is quiet for 10 seconds, the stream carries
  `{"type":"heartbeat"}`. The SDKs skip heartbeats. Raw clients should ignore
  them.
- `POST /v1/exec` and `POST /v1/sessions/{id}/exec` answer normally when the
  work takes under 2 seconds. Longer work commits `200` and writes a newline
  every 10 seconds until the result is ready. JSON parsers ignore the leading
  newlines. A failure after that point arrives as
  `{"error":{"code":"timeout","message":"..."},"status":409}`; the SDKs raise
  it as the usual error with that status.
- Terminals send WebSocket pings every 10 seconds.

These keep-alives let clients keep a response-header timeout and pass through
proxies that close idle connections. The Go SDK's default HTTP client has no
overall timeout. Bound calls with a context, or with `signal` in Node.js.

## Output limits and logs

`POST /v1/exec`, `POST /v1/exec/stream`, `POST /v1/sessions/{id}/exec` and
`POST /v1/jobs` accept optional output options:

- `max_output_lines`: inline line budget across stdout and stderr, after secret
  scrubbing. An unterminated final line counts as a line. `0`/absent means no
  line limit.
- `max_output_tokens` bounds the returned text in `o200k_base` tokens.
  Counting is local and independent of the agent's model. Zero or omission
  disables this budget. The server still enforces its byte ceiling.
- `output_log`: workspace-relative path. When set, the complete output is always
  saved there, even if it stays below the inline limit.

Set both budgets when a tool has a fixed context window. For example,
`{"command":"git diff","max_output_lines":120,"max_output_tokens":2048}`
returns a prefix of at most 120 lines and 2,048 tokens, without a truncation
marker. Check `output_truncated` before assuming the output is complete.
JSON framing and metadata are outside the text budget.

On `GET /v1/text` and MCP `read_file` use `max_lines` and `max_tokens`.
Continue with `next_byte` as `offset`, even if the page ended mid-line.
WebSocket terminals keep sending live `output` events. In `start` set
`max_output_lines` and `max_output_tokens` to keep a bounded ring buffer.
The `exit` result includes the latest text in `output_preview` and reports
whether older text was dropped in `output_truncated`. Echoed input and
control sequences count toward the terminal preview.

```json
{"type":"start","command":"make test","max_output_lines":80,"max_output_tokens":2048,"log_on_overflow":true,"output_log":"logs/tests.log"}
```

The terminal leaves `logs/tests.log` untouched if everything fits. On
overflow it saves the transcript from the beginning, up to the server's log
cap. Omit `output_log` to generate a path. With `log_on_overflow` omitted
or false, an explicit path always saves the transcript and no path means
no logging. Terminal transcripts can contain sensitive input.

For commands, sessions and jobs that exceed an inline limit, Runbox saves the secret-scrubbed
output to a workspace log and returns `log_path`, `output_lines`, `output_bytes`,
`output_truncated` and `log_truncated`. Without `output_log` and below both
limits, no file is created. Generated logs are `.logs/exec_<id>.log`,
`.logs/session_<id>.log`, `.logs/terminal_<id>.log` or `.logs/job_<id>.log`. A log is capped by
`RUNBOX_MAX_OUTPUT_BYTES`; `log_truncated` reports a cap hit. Errors after a
spill include the same fields. `.logs` files are ordinary workspace files;
callers that browse the workspace should hide and expire them. The log and
inline preview merge stdout and stderr in arrival order.

For `POST /v1/exec/stream`, once an inline limit is reached Runbox stops sending
`stdout`/`stderr` events while the command keeps running and writing its log;
heartbeats continue. The `exit` result carries `log_path`, totals and a bounded
`output_preview` when `output_truncated` is true. Without a limit, the full
stream is delivered and `output_log` only records a copy.

Jobs keep their bounded ring buffer and `dropped_bytes` semantics on
`GET /v1/jobs/{id}/output`. The log file is the complete source of truth. Job
metadata includes `log_path`, `output_lines` and `log_truncated` after the log is
written, and output pages include `log_path`.

## Background jobs

Submit the same command JSON to `POST /v1/jobs`. A 202 response contains
`id`, `status`, `started_at` and `output_bytes`. Keep the ID. Losing the
connection after acceptance leaves the job running. Retrying submission
can start another command. Use `GET /v1/jobs` to inspect `{"jobs":[...]}`.
Only jobs belonging to the current identity are visible.

`GET /v1/jobs/{id}` returns status `running`, `succeeded`, `failed`,
`timed_out` or `canceled`. Finished jobs include `finished_at`, with
`exit_code` for normal process exits and `error` for execution failures.
`DELETE` cancels a running job and returns its final state. It is safe to
call on an already completed job.

Read `GET /v1/jobs/{id}/output?offset=0&limit=65536&wait_ms=10000`.
`offset` is an absolute zero-based byte position. `limit` defaults to
65,536 bytes and accepts 4–65,536. `wait_ms` defaults to 0. A long poll
waits up to 30,000 ms for more bytes or completion.

```json
{"output":"done\n","offset":0,"next_offset":5,"dropped_bytes":0,"status":"succeeded","done":true}
```

Pass the returned `next_offset` to the next read until `done`. The job
log merges stdout and stderr in a bounded in-memory ring of at most
`min(RUNBOX_MAX_STDOUT_BYTES, 1 MiB)` bytes. A positive `dropped_bytes`
reports the gap before `offset`. Pass `output_log`, `max_output_lines` or
`max_output_tokens` to keep a durable, complete log in the workspace; otherwise
use command redirection and `GET /v1/path` for downloads.

The registry retains recent completions for up to 30 minutes. New jobs
evict the oldest finished entry at 64 records. Running jobs keep their
slots. Workspace deletion clears its job history. Shutdown cancels jobs
and closes terminals. Job metadata, logs and live processes do not survive
a runner restart.

Jobs, interactive sessions, patches and executions share the global
execution limit. Commands and terminals respect the configured default
and hard timeout. Jobs and terminals pin the UID while allowing concurrent
workspace operations. Deletion returns `409 busy` during an active job or
terminal and the sweeper skips the workspace. Coordinate concurrent writes
in the caller. An ordinary PUT overwrites the file without a prior read.

## Search with standard commands

Pass a command to `POST /v1/exec` or the MCP tool `execute_command`.
Use `rg --files` or `find` for names and `rg -n` or `grep -n` for matches.
For structured output, ask ripgrep for JSON directly.

```json
{"command":"rg --json -F -g '*.go' -- 'func main' src/"}
```

The SDK returns a normal execution result. For ripgrep, exit code 1
means no matches. For large results, use `/v1/exec/stream` or redirect
stdout to a file and download it. Keep shell quoting in mind when
inserting variable input into commands.

## Multi-file patches

Send a Git unified diff to `POST /v1/patch`. Use the usual `a/` and `b/`
prefixes, context and trailing newline. Set `check` to true for a dry run.
Omitting it applies the patch. The runner supplies the diff as standard
input to `git apply` under the workspace UID. Failed checks and mismatched
hunks return `409 patch_failed`. The diff is limited to the smaller of
4 MiB and the upload limit, with an 8 MiB maximum JSON envelope.

```json
{"check":true,"diff":"--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-old\n+new\n--- a/b.txt\n+++ b/b.txt\n@@ -1 +1 @@\n-old\n+updated\n"}
```

Success returns `{"applied":false}` for a check and `{"applied":true}` for
an application. A check does not reserve the files. For exact text
matches within one file, use `PATCH /v1/text`.

## Interactive Linux PTY

Connect to `ws://host:8099/v1/terminal` or `wss://...` with authentication
and identity in the handshake headers. Use a trusted server-side relay for
browser sessions. Native browser WebSocket constructors cannot supply the
required arbitrary headers. Never put the business token in a URL or browser
bundle. Configure the proxy to permit HTTP/1.1 upgrade and long reads.

Send a JSON text frame within ten seconds. The default command is
interactive Bash, with 100 columns and 30 rows. Each connection owns one
PTY, so shell state persists until exit, disconnect or timeout.

```jsonl
{"type":"start","command":"exec /bin/bash --noprofile --norc -i","cols":100,"rows":30,"timeout_seconds":120}
{"type":"input","data":"pwd\n"}
{"type":"resize","cols":132,"rows":40}
{"type":"interrupt"}
{"type":"input","data":"exit\n"}
```

Wait for `ready` before sending input. Receive `output` with `data`, then
`exit` with `result.exit_code` or `error` with `error.code` and `message`.
A PTY combines output streams and can echo input or emit ANSI escapes.
`interrupt` sends Ctrl+C. `close` or disconnect ends the session.
The server caps incoming messages at 128 KiB. Keep consuming output while
writing large inputs.

## MCP

The official Go SDK serves stateless Streamable HTTP on `/mcp` with JSON
responses. Configure the client URL and supply the bearer and identity
headers on every request. Identity is taken only from authenticated HTTP
headers. There is no separate agent process or HTTP loopback call. The
available tools are `execute_command`, `read_file`, `write_file`, `edit_file`,
`list_directory`, `apply_patch`, `start_job`, `list_jobs`,
`get_job`, `job_output`, `stop_job`, `create_session`, `list_sessions`, `get_session`, `exec_session` and `close_session`. Use `tools/list` for input schemas.
Use the HTTP file endpoints for binary uploads and downloads.

The [Go](../sdk/go/README.md), [Node](../sdk/node/README.md) and
[Python](../sdk/python/README.md) SDKs provide official MCP client sessions.
The Python integration requires the `mcp` extra. Close sessions when done.
For executable examples see the [Go tests](../internal/daemon/router/router_exec_files_test.go),
[Python integration](../tests/integration/test_sdks.py) and
[Node integration](../tests/integration/node_sdk.mjs).
