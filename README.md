<p align="center">
  <a href="https://runbox.xyun.dev/en"><img src="docs/assets/banner.svg" alt="Runbox — Persistent Linux workspaces for AI agents" width="100%"></a>
</p>

<p align="center">
  <a href="#one-line-installation">Install</a> ·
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

Runbox gives AI agents **persistent Linux workspaces** managed by a lightweight host daemon (`runboxd`) and local 3-tier sandbox containers (`runbox-exec`). An agent can write scripts, run tests, reconnect later and download a PDF from the same workspace. Each identity gets a Linux UID, `0700` private workspace root and its own package directories. Choose between a `shared` warm container, a `dedicated` per-identity container with idle reaping and Wake-on-Traffic, or a one-shot `ephemeral` container (`--network=none`, optional gVisor `runsc` and pre-warmed standby pool). Start on one host or scale out to a zero-dependency SQLite cluster where clients stream files directly to the assigned host disk.

Use it for internal coding assistants, document pipelines and semi-trusted automation. **Identities share the host kernel and container namespaces.** Put hostile workloads behind a stronger isolation boundary. [Security model](docs/security.md)

[How Runbox works](https://runbox.xyun.dev/en/guide/architecture) · Standalone and cluster diagrams, request flow and recovery.

## One-line installation

Run the installer on Debian/Ubuntu (`.deb`) or RHEL/Rocky/AlmaLinux/Fedora (`.rpm`) to launch the **interactive setup wizard** with real-time download progress bars (choose `简体中文` or `English`, pick `standalone` / `primary` / `worker`, configure custom ports with automatic port-conflict detection, and optionally auto-install Docker Engine):

```bash
curl -fL --progress-bar https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh -o install.sh && sudo sh install.sh
```

Mainland China hosts can install directly from the Gitee domestic mirror (includes Aliyun Docker install & Docker Hub mirror fallback):

```bash
curl -fL --progress-bar https://gitee.com/xiaoyun2003/runbox/raw/main/deploy/install.sh -o install.sh && sudo sh install.sh
```

You can also pass `-y` and `--port` for unattended automation, or install `.deb` / `.rpm` packages directly via `apt-get` or `dnf`:

```bash
# Unattended install with custom business and Admin ports
curl -fL --progress-bar https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh -o install.sh && \
  sudo sh install.sh -y --with-docker --port 18099 --admin-port 18100

# Debian / Ubuntu direct package install (replace amd64 with arm64 on ARM hosts)
curl -fLO --progress-bar https://github.com/xy200303/runbox/releases/download/v0.5.1/runbox_0.5.1_amd64.deb
sudo apt-get install -y ./runbox_0.5.1_amd64.deb

# RHEL / Rocky / AlmaLinux / Fedora direct package install (replace x86_64 with aarch64 on ARM hosts)
curl -fLO --progress-bar https://github.com/xy200303/runbox/releases/download/v0.5.1/runbox-0.5.1-1.x86_64.rpm
sudo dnf install -y ./runbox-0.5.1-1.x86_64.rpm
```

Manage the service lifecycle, configure ports, switch deployment modes and scale out to a cluster using the `runbox` CLI:

| Command | Purpose |
| --- | --- |
| `sudo runbox setup` | Re-open the bilingual interactive wizard (language -> deployment mode -> ports with conflict detection & image) |
| `sudo runbox start` / `stop` / `restart` | Start, stop or restart `runboxd.service` and wait for readiness |
| `sudo runbox status` / `sudo runbox logs -f` | Inspect host role, 3-tier container pool and cluster nodes, or follow live logs |
| `sudo runbox token --raw` | Print the raw business token (`export RUNBOX_TOKEN="$(sudo runbox token --raw)"`) |
| `sudo runbox mode` | Switch between `standalone`, `primary` and `worker` or update `--port` / `--admin-port` |
| `sudo runbox mirror --reload` | Merge mainland China Docker Hub `registry-mirrors` into `/etc/docker/daemon.json` safely |
| `sudo runbox cluster init --advertise <url> --restart` | Promote a standalone host in-place to a SQLite cluster Primary without losing workspaces |
| `sudo runbox join-command` / `sudo runbox join` | Print ready-to-paste Worker join commands on Primary, or join a Worker interactively |
| `sudo runbox schedule on\|off` | Enable or pause local sandbox container scheduling on a Primary online |
| `sudo runbox pull [full\|toolbox\|minimal] --save` | Pull and switch the default host container pool image with live progress & mirror fallback |

## Quick start

If you installed the host package above, load the generated business token into your current shell:

```bash
export RUNBOX_TOKEN="$(sudo runbox token --raw)"
curl -fsS --retry 10 --retry-connrefused http://127.0.0.1:8099/ready
```

Or run a single self-contained Docker container on loopback (for example on macOS, Windows or a local dev box):

```bash
export RUNBOX_TOKEN="$(openssl rand -hex 32)"

docker run -d --name runbox \
  --read-only \
  --tmpfs /tmp:rw,exec,nosuid,size=512m \
  --cap-drop ALL \
  --cap-add CHOWN --cap-add FOWNER --cap-add SETUID \
  --cap-add SETGID --cap-add DAC_OVERRIDE --cap-add KILL \
  --security-opt no-new-privileges:true \
  -p 127.0.0.1:8099:8099 \
  --cpus 2 --memory 2g --pids-limit 256 \
  -e RUNBOX_TOKEN \
  -v runbox-050-data:/workspace \
  xy200303/runbox:v0.5.1

curl -fsS --retry 10 --retry-connrefused http://127.0.0.1:8099/ready
```

Run Python as `alice`, then read its output in a separate request. Expect `exit_code` to be `0` and the download to print `42`.

```bash
curl -fsS http://127.0.0.1:8099/v1/exec \
  -H "Authorization: Bearer $RUNBOX_TOKEN" \
  -H "X-Runbox-Identity: alice" \
  -H "Content-Type: application/json" \
  -d '{"command":"mkdir -p out && python3 -c \"print(6 * 7)\" > out/answer.txt"}'

curl -fsS "http://127.0.0.1:8099/v1/path?path=out/answer.txt" \
  -H "Authorization: Bearer $RUNBOX_TOKEN" \
  -H "X-Runbox-Identity: alice"
```

Keep `RUNBOX_TOKEN` on your server. A business token can select identities within its authorized namespaces. A trusted gateway should strip client-supplied identity headers and set the identity from its authenticated session. [Deployment guide](https://runbox.xyun.dev/en/guide/deploy)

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

Try a targeted edit with the Python SDK. Writes need no version token. Coordinate concurrent updates in the calling agent.

Use `Client` for files and commands on port 8099. Use `AdminClient` on port 8100 only for administration. [SDK examples](https://runbox.xyun.dev/en/guide/clients) · [Token guide](https://runbox.xyun.dev/en/guide/tokens) · [Browser uploads](https://runbox.xyun.dev/en/guide/transfers)

```python
import os
from runbox import Client

sandbox = Client(
    base_url="http://127.0.0.1:8099",
    token=os.environ["RUNBOX_TOKEN"],
    identity="alice",
)
sandbox.write_text("hello.py", "print('hello')\n")
sandbox.edit_text("hello.py", [
    {"old_text": "hello", "new_text": "Runbox", "start_line": 1}
])
print(sandbox.exec("python3 hello.py")["stdout"])  # Runbox
```

For Python MCP support install `python -m pip install 'runbox-sdk[mcp]'`. Use `GET /v1/capabilities` to check the runner. [SDK method reference](docs/agent-api.md) · [Examples](examples/) · [File API](docs/api.md)

## Choose an image

| Variant | Pinned image | Best for |
| --- | --- | --- |
| minimal | `xy200303/runbox:v0.5.0-minimal` | Python, Node.js, Git, ripgrep and PDF text extraction |
| toolbox | `xy200303/runbox:v0.5.0-toolbox` | Native builds, testing, linting and TypeScript |
| full | `xy200303/runbox:v0.5.0` | [Chinese LaTeX and PDF generation](https://runbox.xyun.dev/en/guide/latex), LibreOffice, Pandoc and scientific computing |

The variants share an API. Rolling tags are `latest-minimal`, `latest-toolbox` and `latest`. Switch the host pool image anytime with `sudo runbox pull minimal --save`. See [installed tools](docs/toolchain.md) or [build from source](docs/deployment.md).

## Operate Runbox

Host deployments run `runboxd` on `:8099` (bare-disk fast file/Presign transfers plus local Unix Domain Socket streaming into `exec.sock`) and the [Admin](https://runbox.xyun.dev/en/guide/operations) listener on `127.0.0.1:8100`. Set `RUNBOX_ROLE=primary` to run a zero-dependency SQLite cluster master that also executes workloads locally, enroll additional compute hosts with `sudo runbox join <primary-url> --token <join-token> --advertise <worker-url> --restart`, and live-migrate workspaces host-to-host with `runbox relocate`. Switch to PostgreSQL and Redis when deploying multi-primary high availability. [Cluster routing](https://runbox.xyun.dev/en/guide/cluster) keeps commands and files directly on the assigned host.

## Performance and limits

In a Linux development container with 2 CPUs, 2 GiB RAM, loopback and tmpfs, the median short command took **3.09 ms** over 60 warm samples. A separate scale test measured **3.61 ms** with 10,000 source files and **3.78 ms** with 300,000. Both scale tests kept the output directory empty.

The gateway defaults to caller-controlled parallelism. Configure node or identity budgets and low-space thresholds online. Filesystem limits belong on the volume. Jobs and interpreter sessions end on restart.

[Results and limitations](https://runbox.xyun.dev/en/validation) · [PDF in Chinese](https://runbox.xyun.dev/reports/runbox_benchmark_report.pdf) · [Raw data and reproduction](docs/benchmarks/) · [Production checklist](docs/production.md)

## Development

The Go binaries start in [cmd/runboxd](cmd/runboxd) (host daemon), [cmd/runbox](cmd/runbox) (host CLI) and [cmd/runbox-exec](cmd/runbox-exec) (stateless UDS container executor). See [internal](internal) for pool orchestration, execution and storage, [deploy](deploy) for image definitions and `.deb`/`.rpm` packaging, and [website](website) for the bilingual Fumapress site. Run `make check` before opening a pull request.

[Architecture](docs/architecture.md) · [Documentation](docs/README.md) · [Contributing](CONTRIBUTING.md) · [Report a security issue](SECURITY.md) · [MIT license](LICENSE)
