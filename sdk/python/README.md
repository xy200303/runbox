# Runbox Python SDK

Python client for [Runbox](https://runbox.xyun.dev), the lightweight sandbox for
agent commands and files. Reuse a client for pooled HTTP requests. Use
`with Client(...) as client:` or call `client.close()` when finished.

```bash
pip install runbox-sdk
```

## Quick start

Use the v0.4.1 server for presigned file URLs. Existing v0.4.0 installations can keep their data volumes.

Use the same client for single hosts and clusters. With a token and an HTTPS Server origin,
the SDK checks `GET /v1/capabilities` on the first sandbox request and caches the result for one minute.
When `features.routes` is true, it resolves the assigned Worker and sends commands and files directly
to that host. Set `cluster=False` if your backend can reach only the Server.
Plain HTTP Worker routing requires `allow_http_cluster=True` and should be limited to trusted test networks.
Use `resolve()` on the backend to get the Worker endpoint. Keep the returned access token private.
Only bodyless reads can be retried after a route refresh. Coordinate parallel writes in the caller.

```python
import os
from runbox import Client, Identity

client = Client(
    "http://localhost:8099",
    token=os.environ["RUNBOX_TOKEN"],
    identity="user-42",
    namespace="team-a",
)

result = client.exec('python3 -c "print(6 * 7)"', timeout=30)
print(result["exit_code"], result["stdout"])      # 0 42
```

The client is safe to reuse across threads: bind an identity once, or pass
`identity=` on any call.

## Identity

A workspace request includes an identity and an optional namespace.

| Form | Constructor | Headers sent |
| --- | --- | --- |
| Single identity | `Identity("user-42")` | `X-Runbox-Identity` |
| Tenant + user | `Identity("user-42", "team-a")` | `X-Runbox-Namespace` + `X-Runbox-Identity` |

Omitting the identity or sending an empty namespace returns `400`.

## Run a command

```python
result = client.exec(
    "python3 analyze.py files/input.csv",
    timeout=60,
    files=[FileUpload("files/input.csv", local_path="input.csv")],   # streamed from disk
)

with open("input.csv", "rb") as handle:
    result = client.exec(
        "cat files/input.csv",
        files=[FileUpload("files/input.csv", stream=handle)],  # streamed, never closed
    )
```

Each attachment uses the workspace path supplied to `FileUpload`. `exec` returns the parsed JSON response, including
`exit_code`, `stdout`, `files` and `duration_ms`. Synchronous execution combines stdout and stderr.

Use `max_lines=120, max_tokens=2048` for a text page.
For a bounded WebSocket terminal, pass `max_output_lines=120, max_output_tokens=2048`
at startup. Live output continues. The exit preview keeps the most recent
text within both limits. Set `log_on_overflow=True` to save the terminal
transcript only on overflow. Tokens use `o200k_base`.

Pass `max_output_lines`, `max_output_tokens` or `output_log` to bound inline
output. When a limit is exceeded, Runbox saves the complete output to a workspace
log and returns `log_path`, `output_lines`, `output_bytes` and
`output_truncated`; `output_log` always saves the full output. The same options
work for `exec_stream`, `exec_session` and `start_job`.

## Agent operations

Use a matching runner release. Run `python -m pip install 'runbox-sdk[mcp]'`
to include the optional MCP client. The standard install includes urllib3
and websockets. Use the client from the quick start.

```python
import asyncio

client.write_text("hello.py", "print(42)\n")
job = client.start_job("python3 hello.py")
offset = 0
while True:
    page = client.job_output(job["id"], offset=offset, wait_ms=10000)
    print(page["output"], end="")
    if page["done"]:
        break
    offset = page["next_offset"]

async def inspect_file():
    async with client.mcp() as session:
        result = await session.call_tool("read_file", {"path": "hello.py"})
        print(result.content[0].text)

asyncio.run(inspect_file())
```

Use `client.exec("rg -n -- print hello.py")` to search. See
[protocols and methods](https://github.com/xy200303/runbox/blob/main/docs/agent-api.md) and the
[Python streaming and terminal examples](../../tests/integration/test_sdks.py).

## Files

```python
uploaded = client.upload_file("files/report.xlsx", "report.xlsx")       # -> {"path": "files/report.xlsx", ...}
client.upload("notes.txt", b"hello")
client.upload_batch([FileUpload("a.csv", local_path="a.csv"), FileUpload("b.csv", local_path="b.csv")])
entries = client.list("out")
client.delete_workspace()                          # keeps the identity and its UID
```

Downloads can go to a path or to any file-like object:

```python
client.download_path("out/report.csv", "report.csv")
client.download_path_to("out/report.csv", sink)    # sink: anything with .write()
client.download_archive(["out", "tmp"], "artifacts.tar")
client.download_archive_to(["out"], sink)
```

## Streaming and forwarding

`open_path` returns a streaming `urllib3.HTTPResponse`. Close it after reading.
`iter_path` yields chunks, which is what a framework response wants:

```python
from fastapi import FastAPI
from fastapi.responses import StreamingResponse

app = FastAPI()

@app.get("/files")
def download(path: str):
    return StreamingResponse(client.iter_path(path), media_type="application/octet-stream")
```

Forwarding a byte range (video scrubbing, resumable downloads) works the same
way; the runner answers with `206` and `Content-Range`, and the SDK passes the
body straight through:

```python
@app.get("/files")
def download(path: str, range: str | None = None):
    return StreamingResponse(client.iter_path(path, range_header=range))
```

A whole directory as one tar stream:

```python
@app.get("/archive")
def archive():
    return StreamingResponse(
        client.iter_archive(["out", "tmp/step2"]),
        media_type="application/x-tar",
        headers={"Content-Disposition": 'attachment; filename="artifacts.tar"'},
    )
```

If you need the response itself — headers, status, manual chunking — use
`open_path` / `open_archive` and close what you get back:

```python
response = client.open_path("out/report.pdf", range_header="bytes=0-1023")
try:
    print(response.status, response.getheader("Content-Length"))
    for chunk in iter(lambda: response.read(65536), b""):
        handle(chunk)
finally:
    response.close()
```

Streaming stops when the client disconnects: the generator's `finally` closes
the response, and the runner notices the closed connection.

## Health and limits

```python
client.health()
client.ready()
client.capabilities()                  # limits and detected tooling
client.wait_ready(timeout=30)
client.metrics()
```

## Errors

Every non-2xx response raises `RunboxError` with `status`, `code` and
`message`:

```python
from runbox import RunboxError

try:
    client.exec("rm -rf out && echo gone")
except RunboxError as error:
    if error.code in ("busy", "quota_exceeded"):
        ...                            # retry later, or clean the workspace
    elif error.code == "timeout":
        ...                            # raise the timeout
    else:
        raise
```

Common codes: `400` bad identity or path, `401` bad bearer token, `404` path
missing or owned by another identity, `409` `busy` / `quota_exceeded`, `413`
request too large.

## Stop a job across Workers

Use the Controller's management origin and a separate token with `monitor.read`
and `tasks.stop` for the target namespace. The example assumes `job_id` is
the job ID returned by the execution client for a job you intend to stop.
The management reference also includes the Worker and identity hash. Pass the
reference from the task list unchanged. On a standalone server the task ID
already matches the execution job ID.

```python
import os
from runbox import AdminClient

with AdminClient(os.environ["RUNBOX_ADMIN_URL"], os.environ["RUNBOX_ADMIN_TOKEN"]) as admin:
    task = next((row for row in admin.list_tasks("acme") if row["job_id"] == job_id), None)
    if task and task["status"] == "running":
        admin.stop_task(task["id"])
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

```python
view = admin.update_policy({"max_upload_bytes": 4 << 20}, namespace="acme")
print(view["effective"]["max_upload_bytes"], view["sources"]["max_upload_bytes"])
# To restore inheritance, send {"max_upload_bytes": None}.
```

## Browser uploads

On the trusted backend, use `Client` for sandbox operations and `AdminClient` for management. With a business client named `sandbox`, issue one signed URL using `sandbox.presign("PUT", "in/report.pdf", max_bytes=5242880, origin="https://app.example")`. Return only the URL to the browser. Keep business and Worker credentials private. Send raw bytes with `Content-Type: application/octet-stream`. [View the request flow](https://runbox.xyun.dev/en/guide/transfers).
