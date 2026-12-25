---
icon: Code
title: HTTP API
description: Runbox v0.5 routes for execution, sessions, patches, bare-disk file transfers, 3-tier isolation routing and administration.
---

## Request routing

Standalone requests send a business token, [identity headers](/en/guide/identity), and optional container isolation headers (`X-Runbox-Isolation: shared|dedicated|ephemeral`, `X-Runbox-Stateless: true`). In a cluster the SDK calls `POST /v1/routes/resolve` and sends only the short-lived JWT to `:8099` on the assigned host. On host container pool deployments, `/v1/path`, `/v1/files/batch`, `/v1/archive`, `/v1/transfers` and `DELETE /v1/workspace` execute directly on host disk without waking sleeping containers, while execution and terminal routes stream over `exec.sock`. [Management](/en/guide/operations) uses a separate listener.

## Commands and files

| HTTP | Endpoint |
| --- | --- |
| GET | `/health` · `/ready` · `/metrics` · `/v1/capabilities` |
| POST | `/v1/exec` · `/v1/exec/stream` · `/v1/patch` |
| GET / POST | `/v1/jobs` · `/v1/sessions` |
| GET / DELETE | `/v1/jobs/{id}` · `/v1/sessions/{id}` |
| GET | `/v1/jobs/{id}/output` · `/v1/terminal` (WebSocket) |
| POST | `/v1/sessions/{id}/exec` |
| GET / PUT / PATCH | `/v1/text?path=src/main.py` |
| GET / HEAD / PUT / DELETE | `/v1/path?path=src/main.py` |
| GET | `/v1/list` · `/v1/archive?path=out` |
| POST | `/v1/files/batch` · `/v1/transfers` |
| DELETE | `/v1/workspace` |
| GET / POST / DELETE | `/mcp` (Streamable HTTP) |

## Upload and download

Specify a workspace-relative path using forward slashes. Missing parent directories are created automatically. A new file returns 201, a replacement returns 200. Downloads support `Range`.

```bash
url=http://127.0.0.1:8099
headers=(-H "Authorization: Bearer $RUNBOX_TOKEN" -H 'X-Runbox-Identity: alice')
curl -fsS "$url/v1/path?path=project/report.tex" "${headers[@]}" \
  -H 'Content-Type: application/octet-stream' -T report.tex
curl -fsS "$url/v1/path?path=project/report.tex" "${headers[@]}" -o copy.tex
curl -fsS "$url/v1/files/batch" "${headers[@]}" \
  -F 'manifest=[{"path":"a/report.tex"},{"path":"b/report.tex"}]' \
  -F 'files=@report.tex' -F 'files=@copy.tex'
```

Send `manifest` before `files` for batch uploads and command attachments. Files commit individually in order. Earlier commits survive a later failure. For [browser transfers](/en/guide/transfers), the backend sends `presign: true` to `POST /v1/transfers`. Return only the signed URL to the browser.

## Handling errors

Check credentials on 401, permissions and namespace on 403, resource budgets on 409 `busy` and request size on 413. If a command or mutation loses its response, confirm the outcome before retrying. See the [API reference](https://github.com/xy200303/runbox/blob/main/docs/api.md).
