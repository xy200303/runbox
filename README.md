<p align="center">
  <a href="https://runbox.xyun.dev/en"><img src="docs/assets/banner.svg" alt="Runbox — Persistent Linux workspaces for AI agents" width="100%"></a>
</p>

<p align="center">
  <a href="https://github.com/xy200303/runbox/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/xy200303/runbox?color=2455dc"></a>
  <a href="https://hub.docker.com/r/xy200303/runbox"><img alt="Docker Hub" src="https://img.shields.io/docker/pulls/xy200303/runbox?color=2455dc"></a>
  <a href="https://pypi.org/project/runbox-sdk/"><img alt="PyPI" src="https://img.shields.io/pypi/v/runbox-sdk?color=2455dc"></a>
  <a href="https://www.npmjs.com/package/runbox-sdk"><img alt="npm" src="https://img.shields.io/npm/v/runbox-sdk?color=2455dc"></a>
  <a href="LICENSE"><img alt="MIT" src="https://img.shields.io/badge/license-MIT-2455dc"></a>
</p>

<p align="center">
  <a href="https://runbox.xyun.dev/en">Documentation</a> ·
  <a href="examples/README.md">Examples</a> ·
  <a href="https://runbox.xyun.dev/en/guide/api">HTTP API</a> ·
  <a href="https://runbox.xyun.dev/en/guide/architecture">Architecture</a> ·
  <a href="CHANGELOG.md">Changelog</a> ·
  <a href="README.zh-CN.md">简体中文</a>
</p>

# Runbox

**Give each agent a Linux workspace it can come back to.** Runbox is a self-hosted service for running commands, editing files and opening terminals from your application. An agent can install a tool, write a script and come back in another session to finish the job. Your backend chooses which workspace to open on each request.

| What you are building | How Runbox fits |
| --- | --- |
| Coding agent | Search with `rg`, edit a file, run tests and stream the result. Leave a build running as a background job. |
| Document assistant | Share templates read-only, compile with Typst or LaTeX, and let a browser download the PDF through a signed URL. |
| Multi-tenant platform | Separate tenants by namespace, choose an image and limits per group, and inspect files and tasks in Admin. |

## Install on the host

Start with one host running Linux containers. Use Docker Engine on Linux or Docker Desktop on macOS and Windows. The [deployment guide](docs/deployment.md) covers prerequisites, the Gitee mirror and service configuration.

**Linux / macOS**

```bash
curl -fL https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh -o install.sh && sudo sh install.sh
```

**Windows · PowerShell**

```powershell
Invoke-RestMethod https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.ps1 -OutFile install.ps1
.\install.ps1
```

For an independent Docker Engine in Ubuntu, run `.\install.ps1 -WSL2` instead of the last command. This [optional mode](docs/deployment.md#optional-windows-installation-in-wsl2) uses `http://127.0.0.1:38099`.

## Run your first program

Run `runbox doctor` on the host. Open [Admin](http://127.0.0.1:8099/admin/) with the credentials shown by `runbox token`. Create a `group_runner` token for a test group. Set `RUNBOX_TOKEN` in your backend environment and install the SDK with `python -m pip install runbox-sdk`. Set `RUNBOX_URL` if you use a different address.

Run this Python code on the backend. It writes a program in the `runbox-demo` workspace, runs it in Linux and reads the result in a separate request. Repeating the demo replaces `answer.py` and `answer.txt` in that workspace.

```python
import os
from runbox import Client

with Client(
    os.getenv("RUNBOX_URL", "http://127.0.0.1:8099"),
    token=os.environ["RUNBOX_TOKEN"],
    identity="runbox-demo",
) as client:
    client.write_text("answer.py", "print(6 * 7)\n")
    result = client.exec("python3 answer.py > answer.txt", timeout=30)
    if result["exit_code"] != 0:
        raise SystemExit(result["stdout"] or "answer.py failed")
    print(client.read_text("answer.txt")["content"].strip())  # 42
```

You should see `42`. Open the same workspace in Admin to inspect both files. You can use any writable relative path in the workspace.

| SDK | Install in your application | Runnable example |
| --- | --- | --- |
| [Python](sdk/python) | `python -m pip install runbox-sdk` | [quickstart.py](examples/python/quickstart.py) |
| [Node.js](sdk/node) | `npm install runbox-sdk` | [quickstart.mjs](examples/node/quickstart.mjs) |
| [Go](sdk/go) | `go get github.com/xy200303/runbox/sdk/go@latest` | [main.go](examples/go/main.go) |
| HTTP | curl | [curl.sh](examples/curl.sh) |

Use `Client` for commands and files, and `AdminClient` for groups, policies and tokens. [Agent protocols](docs/agent-api.md) cover HTTP, WebSocket and MCP.

## How workspaces and routing work

**Group + optional namespace + identity** selects the workspace. For example, `billing / acme / alice` and `billing / beta / alice` store separate files. Rotating a token keeps the same workspace. Give the browser a [signed URL](https://runbox.xyun.dev/en/guide/transfers) for one transfer. Keep service tokens and Worker credentials on the backend.

```mermaid
flowchart LR
    A["Backend + SDK"] -->|"Resolve workspace"| S["Server"]
    S -->|"Worker address and grant"| A
    A -->|"Commands and file streams"| W["Worker"]
    W --> F["Workspace files"]
    W --> E["runbox-exec"]
```

A single host handles both roles. In a cluster, the SDK discovers routing over HTTPS and sends commands and files directly to the assigned Worker. See the [request paths](docs/architecture.md) and [production checklist](docs/production.md).

Choose `shared` to reuse a running container, `dedicated` to give a workspace its own container, or `ephemeral` for a one-off run. Review the [security model](docs/security.md) before running untrusted code. Use [shared directories](docs/shared-directories.md) to put read-only skills beside a user’s own writable files.

## Choose a runtime image

| Image | [Docker Hub](https://hub.docker.com/r/xy200303/runbox/tags) | Typical tools |
| --- | --- | --- |
| minimal | `xy200303/runbox:v0.6.18-minimal` | Python, Node.js, Git, ripgrep, Poppler |
| toolbox | `xy200303/runbox:v0.6.18-toolbox` | minimal plus native build tools, linters and TypeScript |
| full | `xy200303/runbox:v0.6.18` | toolbox plus Typst, LaTeX, CJK fonts, Inkscape, LibreOffice and FFmpeg |

Use `GET /v1/capabilities` to inspect the runtime. See the [tool inventory and rootless installs](docs/toolchain.md) and [typesetting examples](https://runbox.xyun.dev/en/guide/latex).

## Evaluate and contribute

[Run Sandbox Bench, Harbor and Inspect AI](evaluations/README.md) against a disposable local Runbox. Measure the first command and file round trips, then verify workspace tasks with a reference solution and a no-op control.

- [Benchmark reports and raw data](docs/benchmarks/README.md) cover **v0.5.0 and earlier**. Each report describes the hardware, workload and reproduction steps for that version.
- Start with the [source map](docs/architecture.md#source-map), [contributor guide](CONTRIBUTING.md) and `make help`.
- [Report a bug](https://github.com/xy200303/runbox/issues/new/choose) · [Report a vulnerability privately](SECURITY.md) · [MIT](LICENSE)
