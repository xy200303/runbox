---
icon: Bot
title: Agent integration
description: Connect to Runbox with HTTP, MCP or WebSocket. Edit text by line, stream command output, follow background jobs and control an interactive terminal.
---

Use Runbox 0.4.0 or later. Check `GET /v1/capabilities` and configure a [client](/en/guide/quickstart#connect-an-sdk) for each workspace. Go, Python and Node.js support the same operations. The examples below use the Python client.

## Search and edit

Run standard commands such as `rg --files` and `rg --json` through `exec`. A ripgrep exit code of 1 means no matches. Read only the lines you need when you already know the path.

```python
client.write_text("hello.py", "print('hello')\n")
print(client.exec("rg -n -F -- hello hello.py")["stdout"])
print(client.read_text("hello.py", start_line=1, end_line=1))
client.edit_text("hello.py", [
    {"old_text": "hello", "new_text": "Runbox", "start_line": 1}
])
```

`PUT /v1/text` overwrites a UTF-8 file. `PATCH /v1/text` replaces exact text. Supply a starting line to resolve ambiguous matches. Coordinate concurrent writes in the calling agent. There are no version tokens. For multiple files, send a Git unified diff to `POST /v1/patch` with `check: true` for a dry run.

## Stream a command

`POST /v1/exec/stream` returns NDJSON. Output events may contain partial lines. Disable response buffering in your proxy. A disconnect cancels the foreground command.

```python
for event in client.exec_stream("python3 -u hello.py"):
    if event["type"] in ("stdout", "stderr"):
        print(event["data"], end="")
    elif event["type"] == "exit":
        print(event["result"]["exit_code"])
    elif event["type"] == "error":
        print(event["error"])
```

## Background jobs

Use a job for work that should continue after the request ends. Save the job ID and the byte offset to resume reading after a reconnect.

```python
job = client.start_job("python3 -m unittest discover", timeout=120)
offset = 0
while True:
    page = client.job_output(job["id"], offset=offset, wait_ms=10000)
    if page["dropped_bytes"]:
        print("Earlier output rolled off the buffer")
    print(page["output"], end="")
    offset = page["next_offset"]
    if page["done"]:
        break
print(client.job(job["id"])["status"])
```

Use `client.jobs()` to list jobs and `client.stop_job(job["id"])` to stop one. Logs are bounded by 1 MiB and the configured output limit. Redirect output to a file for a complete record. Job state and buffers are lost on runner restart.

## WebSocket terminal

A PTY keeps shell state until the connection closes. Forward the authentication and identity headers at the upgrade. Use a trusted backend for browser clients.

```python
with client.terminal() as term:
    term.send("resize", cols=120, rows=36)
    term.send("input", data="pwd\nexit\n")
    while True:
        event = term.receive()
        if event["type"] == "output":
            print(event["data"], end="")
        if event["type"] in ("error", "exit"):
            break
```

## MCP tools

Install `python -m pip install 'runbox-sdk[mcp]'`. Connect to `/mcp` via Streamable HTTP with both headers on every request. Use `tools/list` to discover schemas. File uploads and downloads still use [HTTP](/en/guide/api#files-and-text).

```python
async def inspect(client):
    async with client.mcp() as session:
        return await session.call_tool(
            "execute_command", {"command": "rg --files"}
        )
```

[SDK method names and protocol details](https://github.com/xy200303/runbox/blob/main/docs/agent-api.md)

## Reuse a process

Create a `shell`, `python` or `node` session to keep imports and variables across calls. Print each result. Calls on the same interpreter run in order. Separate sessions and ordinary commands share the resource gateway. A timeout closes the interpreter. Use a job for work that must survive a dropped request.

```python
session = client.create_session("python", idle_timeout_seconds=30, lifetime_seconds=120)
try:
    client.exec_session(session["id"], "values = [12, 30]")
    print(client.exec_session(session["id"], "print(sum(values))")["stdout"])
finally:
    client.close_session(session["id"])
```

MCP · `create_session`, `list_sessions`, `get_session`, `exec_session`, `close_session`.
