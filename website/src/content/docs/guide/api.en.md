---
icon: Braces
title: HTTP API
description: Look up Runbox HTTP routes, authentication, multipart uploads, range requests, tar downloads, background jobs and recovery from quota errors.
---

Send `Authorization: Bearer <RUNBOX_API_KEY>` and one [identity](/en/guide/identity) on workspace requests. The default port is `8099`. Check `GET /health` and `GET /ready` without authentication. Use authenticated `GET /metrics` for Prometheus and `GET /v1/capabilities` for limits, features and detected tools.

## Commands and tools

| Method | Path | Result |
| --- | --- | --- |
| POST | `/v1/exec` | One JSON response with exit code, output and files |
| POST | `/v1/exec/stream` | Newline-delimited JSON events |
| POST / GET | `/v1/jobs` | Start or list jobs |
| GET / DELETE | `/v1/jobs/{id}` | Inspect or stop one job |
| GET | `/v1/jobs/{id}/output` | Read output from a byte offset |
| GET | `/v1/terminal` | WebSocket upgrade for a Linux PTY |
| POST | `/mcp` | MCP Streamable HTTP |

```bash
curl -fsS http://127.0.0.1:8099/v1/exec \
  -H "Authorization: Bearer $RUNBOX_API_KEY" \
  -H "X-Runbox-Identity: alice" \
  -H "Content-Type: application/json" \
  -d '{"command":"python3 -c \"print(6*7)\"","timeout_seconds":10}'
```

Read `exit_code` even on HTTP success. For a single command with attachments, post multipart fields `command` and repeated `files`. Each input is available at `files/<name>`.

## Files and text

| Method | Path | Action |
| --- | --- | --- |
| POST | `/v1/files` | Upload multipart field `file` |
| POST | `/v1/files/batch` | Upload repeated `files` fields |
| GET / DELETE | `/v1/path?path=out/report.pdf` | Stream or remove a path |
| GET | `/v1/list?path=out` | List a directory |
| GET | `/v1/archive?path=out&path=src` | Stream multiple paths as tar |
| GET / PUT / PATCH | `/v1/text` | Read lines, overwrite UTF-8 or replace exact text |
| POST | `/v1/patch` | Check or apply a unified diff |
| DELETE | `/v1/workspace` | Remove all files and reclaim the UID |

Use the returned path directly. A gateway can pipe both streams without a temporary file. For partial downloads, send a `Range` header on `GET /v1/path`.

```bash
curl -fsS http://127.0.0.1:8099/v1/files \
  -H "Authorization: Bearer $RUNBOX_API_KEY" \
  -H "X-Runbox-Identity: alice" -F "file=@./report.pdf"

curl -fsS "http://127.0.0.1:8099/v1/path?path=files/report.pdf" \
  -H "Authorization: Bearer $RUNBOX_API_KEY" \
  -H "X-Runbox-Identity: alice" -o copy.pdf
```

## Error handling

Errors include `code` and `message`. Check credentials for `401`, identity and parameters for `400`, visibility for `404` and size limits for `413`. For `409`, inspect the code. Back off on `busy`. On `quota_exceeded` use `DELETE /v1/path` to free space. Commands including `rm` cannot start while over quota.

[Request and response schemas](https://github.com/xy200303/runbox/blob/main/docs/api.md)
