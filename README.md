<p align="center">
  <a href="https://runbox.xyun.dev/en"><img src="docs/assets/banner.svg" alt="Runbox — Persistent Linux workspaces for AI agents" width="100%"></a>
</p>

<p align="center">
  <a href="#quick-start">Quick start</a> ·
  <a href="https://runbox.xyun.dev/en/guide/agent">Agent guide</a> ·
  <a href="https://runbox.xyun.dev/en/guide/api">HTTP API</a> ·
  <a href="https://runbox.xyun.dev/en/validation">Benchmarks</a> ·
  <a href="https://hub.docker.com/r/xy200303/runbox/tags">Docker Hub</a> ·
  <a href="README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <a href="https://github.com/xy200303/runbox/actions/workflows/ci.yml"><img src="https://github.com/xy200303/runbox/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/xy200303/runbox/releases/latest"><img src="https://img.shields.io/github/v/release/xy200303/runbox?color=1c50f6" alt="Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-1c50f6" alt="MIT"></a>
</p>

# Runbox

Runbox gives AI agents **persistent Linux workspaces** in one self-hosted Docker container. An agent can write a script, run tests, reconnect later and download a PDF from the same workspace. Each identity gets a Linux UID, private files, package directories and a usage quota. SQLite and the workspaces live on a single volume.

Use it for internal coding assistants, document pipelines and semi-trusted automation. **Identities share the host kernel and container namespaces.** Put hostile workloads behind a stronger isolation boundary. [Security model](docs/security.md)

## Quick start

Start the full image on loopback using Docker with Linux containers, Bash, OpenSSL and curl. Keep the shell open for the next two requests.

```bash
export RUNBOX_API_KEY="$(openssl rand -hex 32)"

docker run -d --name runbox \
  --read-only \
  --tmpfs /tmp:rw,exec,nosuid,size=512m \
  --cap-drop ALL \
  --cap-add CHOWN --cap-add FOWNER --cap-add SETUID \
  --cap-add SETGID --cap-add DAC_OVERRIDE --cap-add KILL \
  --security-opt no-new-privileges:true \
  -p 127.0.0.1:8099:8099 \
  -e RUNBOX_API_KEY="$RUNBOX_API_KEY" \
  -v runbox-data:/workspace \
  xy200303/runbox:v0.3.0

curl -fsS --retry 10 --retry-connrefused http://127.0.0.1:8099/ready
```

Run Python as `alice`, then read its output in a separate request. Expect `exit_code` to be `0` and the download to print `42`.

```bash
curl -fsS http://127.0.0.1:8099/v1/exec \
  -H "Authorization: Bearer $RUNBOX_API_KEY" \
  -H "X-Runbox-Identity: alice" \
  -H "Content-Type: application/json" \
  -d '{"command":"mkdir -p out && python3 -c \"print(6 * 7)\" > out/answer.txt"}'

curl -fsS "http://127.0.0.1:8099/v1/path?path=out/answer.txt" \
  -H "Authorization: Bearer $RUNBOX_API_KEY" \
  -H "X-Runbox-Identity: alice"
```

Keep `RUNBOX_API_KEY` on your server. Anyone who holds it can select any identity. A trusted gateway should strip client-supplied identity headers and set the identity from its authenticated session. [Deployment guide](https://runbox.xyun.dev/en/guide/deploy)

## Connect an agent

| Task | Use |
| --- | --- |
| Search and inspect code | Execute `rg -n`, `rg --json` or `git diff`, then read a line range with `GET /v1/text` |
| Edit files | Write UTF-8, replace exact text or check a multi-file Git diff with `POST /v1/patch` |
| Follow a build | Read NDJSON from `POST /v1/exec/stream` or use `POST /v1/jobs` to keep working after a disconnect |
| Debug interactively | Open a Linux PTY over WebSocket at `/v1/terminal` |
| Connect an MCP host | Discover tools with `tools/list` over Streamable HTTP at `/mcp` |
| Transfer artifacts | Stream HTTP uploads, download byte ranges or fetch a directory as tar |

### SDKs

| SDK | Install | Stream in / out |
| --- | --- | --- |
| [Python](sdk/python) | `python -m pip install runbox-sdk` | `upload_stream` / `open_path` |
| [Node.js](sdk/node) | `npm install runbox-sdk` | `uploadStream` / `openPath` |
| [Go](sdk/go) | `go get github.com/xy200303/runbox/sdk/go` | `Upload` / `OpenPath` |

Try a targeted edit with the Python client. Writes need no version token. Coordinate concurrent updates in the calling agent.

```python
import os
from runbox import Client, Identity

client = Client(
    "http://127.0.0.1:8099",
    api_key=os.environ["RUNBOX_API_KEY"],
    identity=Identity(token="alice"),
)
client.write_text("hello.py", "print('hello')\n")
client.edit_text("hello.py", [
    {"old_text": "hello", "new_text": "Runbox", "start_line": 1}
])
print(client.exec("python3 hello.py")["stdout"])  # Runbox
```

For Python MCP support install `python -m pip install 'runbox-sdk[mcp]'`. Use `GET /v1/capabilities` to check the runner. [SDK method reference](docs/agent-api.md) · [Examples](examples/) · [File API](docs/api.md)

## Choose an image

| Variant | Pinned image | Best for |
| --- | --- | --- |
| minimal | `xy200303/runbox:v0.3.0-minimal` | Python, Node.js, Git, ripgrep and PDF text extraction |
| toolbox | `xy200303/runbox:v0.3.0-toolbox` | Native builds, testing, linting and TypeScript |
| full | `xy200303/runbox:v0.3.0` | [Chinese LaTeX and PDF generation](https://runbox.xyun.dev/en/guide/latex), LibreOffice, Pandoc and scientific computing |

The variants share an API. Rolling tags are `latest-minimal`, `latest-toolbox` and `latest`. See [installed tools](docs/toolchain.md) or [build from source](docs/deployment.md).

## Performance and limits

On a Linux container with 2 CPUs, 2 GiB RAM, loopback and tmpfs, the median short command took **3.99 ms** over 60 warm samples. With 10,000 additional empty files it took **75.51 ms**. Reading 4 KiB directly in that larger workspace took **0.63 ms**.

The execution quota is a preflight check. A running command can exceed it. Set hard disk limits on the volume and control outbound traffic at the network layer. Jobs and their log buffers are held in memory and end on restart.

[Results and limitations](https://runbox.xyun.dev/en/validation) · [PDF in Chinese](https://runbox.xyun.dev/reports/runbox_benchmark_report.pdf) · [Raw data and reproduction](docs/benchmarks/) · [Production checklist](docs/production.md)

## Development

The Go service starts in [cmd/runboxd](cmd/runboxd). See [internal](internal) for execution and storage, [deploy](deploy) for image definitions and [website](website) for the bilingual Fumapress site. Run `make check` before opening a pull request.

[Architecture](docs/architecture.md) · [Documentation](docs/README.md) · [Contributing](CONTRIBUTING.md) · [Report a security issue](SECURITY.md) · [MIT license](LICENSE)
