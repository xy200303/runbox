<p align="center">
  <a href="https://runbox.xyun.dev/en"><img src="docs/assets/banner.svg" alt="Runbox — Persistent Linux workspaces for AI agents" width="100%"></a>
</p>

<p align="center">
  <a href="#six-sandbox-pain-points-runbox-eliminates">Why Runbox</a> ·
  <a href="#one-line-installation">Install</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#group--multi-tenant-isolation">Groups & Tenants</a> ·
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

Runbox gives AI agents **persistent Linux workspaces** across **Linux**, **macOS**, and **Windows** hosts. A lightweight host daemon (`runboxd`) exposes a single port (`:8099`) serving bare-disk fast file transfers, presigned browser uploads/downloads, `/mcp` Streamable HTTP, command execution, and the `/admin/` Admin UI. Inside each container, the stateless executor (`runbox-exec`) publishes **zero TCP ports**, listening exclusively on a root-owned `0700` `exec.sock` (bind-mounted directly on Linux, or streamed over Docker Engine's native `vsock` / `\\.\pipe\docker_engine` connection on macOS and Windows).

Each identity gets a dedicated Linux UID, `0700` private workspace directory, and isolated package paths. Run workloads in a `shared` warm container, a `dedicated` per-identity container with idle sleep and Wake-on-Traffic, or a one-shot `ephemeral` container (`--network=none`, optional gVisor `runsc`, and warm standby pool). Start on a single host with built-in SQLite and scale out to multi-host clusters anytime without changing SDK initialization parameters. [Security model](docs/security.md) · [How Runbox works](https://runbox.xyun.dev/en/guide/architecture)

## Six sandbox pain points Runbox eliminates

| Common developer complaint | Typical sandbox behavior | How Runbox solves it natively |
| --- | --- | --- |
| **Static token sprawl & restart-to-revoke** | Multiple plaintext keys in env vars requiring daemon restarts to revoke or add scopes; or heavy RBAC interpreters adding lock contention on every call | **1 Master `RUNBOX_TOKEN` + online `rb_<8hex>_<secret>` sub-tokens**. Lock-free `< 15 ns` bitmask + precompiled `glob` checks in memory, **zero-downtime grace-period rotation**, instant revocation, optional `RUNBOX_READONLY_TOKEN`, and a separate `rbj_...` cluster Join Token |
| **Multi-app & SaaS multi-tenancy tangled together** | Either every app on a host shares one rigid container config, or tokens hard-lock `namespace` so 500 SaaS tenants force 500 separate API keys | **`Group -> Namespace -> Identity` 3-tier isolation**. Isolate distinct apps physically by `Group` (separate container pool, image, quotas, directory); pass any `Namespace` freely per SaaS tenant inside a group; scale from single-host to cluster with zero SDK config changes |
| **Leaked API keys in container env & stdout logs** | Secrets injected via container env vars persist across turns and leak straight to browsers or logs whenever code prints `os.environ` or crashes | **Per-exec ephemeral in-memory `secrets` + automatic output scrubbing**. Secrets exist only in the child process memory for that single run, and any matching values in `stdout`, streams, or job logs are masked to `***` before leaving the gateway |
| **Either completely offline or wide-open to SSRF & cloud metadata** | `--network=none` breaks LLM APIs and package installs; default bridge networking exposes internal databases and `169.254.169.254` IAM credentials | **`public_only` safe egress by default**. Kernel `rtnetlink` unreachable routes block `RFC1918` private subnets and `169.254.0.0/16` metadata inside the container netns, then irrevocably drop `CAP_NET_ADMIN` before `exec.sock` opens (`none` and `full` selectable per group) |
| **Mysterious PyTorch / browser crashes & opaque `exit 137`** | Docker's 64 MiB `/dev/shm` crashes PyTorch/Playwright; OpenBLAS/NumPy spawn 64 threads per call and thrash CPU; killed runs return a vague `137` | **AI-ready container defaults + structured `termination_reason`**. Auto-sizes `/dev/shm` from container RAM, clamps scientific thread pools by default, mounts `/proc` with `hidepid=2`, and reports exact `termination_reason` (`oom_killed`, `timeout`, `pids_limit`, `canceled`) |
| **Per-second cloud billing vs. K8s / microVM ops burden** | Managed cloud sandboxes add cold-start latency, public-internet file hops, and data-residency risk; DIY options demand bare-metal KVM, K8s, and external DBs | **Single-binary self-hosting + bare-disk dual channel**. One-line install on Linux, macOS, and Windows with embedded SQLite and `/admin/` Admin UI; **3.09 ms** median warm exec and **1047.5 MiB/s** bare-disk downloads without waking sleeping containers |

## One-line installation

Re-running the installer automatically detects existing installations and performs a lossless in-place upgrade while preserving `runboxd.env`, all space tokens, and workspaces. Pre-configured system Docker registry mirrors are automatically detected and reused first.

**Linux (`.deb` / `.rpm`) & macOS (Intel / Apple Silicon)**:

```bash
# Global (GitHub)
curl -fL --progress-bar https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh -o install.sh && sudo sh install.sh

# Mainland China high-speed mirror (Gitee)
curl -fL --progress-bar https://gitee.com/xiaoyun2003/runbox/raw/main/deploy/install.sh -o install.sh && sudo sh install.sh
```

**Windows (x64 / ARM64, PowerShell)**:

```powershell
# Global (GitHub)
irm https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.ps1 -OutFile install.ps1; .\install.ps1

# Mainland China mirror (Gitee)
irm https://gitee.com/xiaoyun2003/runbox/raw/main/deploy/install.ps1 -OutFile install.ps1; .\install.ps1
```

**Optional WSL2 mode**. Download the installer above, then run `.\install.ps1 -WSL2` to install Ubuntu, Docker Engine and Runbox in a dedicated distribution. Windows clients use `http://127.0.0.1:38099`. The installer without this switch keeps the native Windows path. [WSL2 setup and management](docs/deployment.md#optional-windows-installation-in-wsl2)

Manage services, space tokens, container images, and cluster nodes with the `runbox` CLI or `http://127.0.0.1:8099/admin/`:

| Command | Purpose |
| --- | --- |
| `runbox setup` / `runbox upgrade` | Open the Charm TUI setup wizard, or upgrade binaries & sandbox image in-place |
| `runbox start` / `stop` / `restart` | Control the background service (`systemd` / `launchd` / Windows Service) |
| `runbox status` / `runbox doctor` | Inspect daemon readiness, container pool stats, Docker mirrors, and gVisor |
| `runbox token` / `runbox token --raw` | Show the master `RUNBOX_TOKEN` and `/admin/` URL, or print the raw token |
| `runbox token create bi --dir /data/bi --isolated` | Issue an isolated business space `RUNBOX_TOKEN` with its own directory & container |
| `runbox cluster init --advertise <url> --restart` | Enable SQLite cluster master mode in-place while preserving existing workspaces |
| `runbox join-command` / `runbox join` | Print Worker join commands on the server, or join a new Worker host |
| `runbox pull [full\|toolbox\|minimal] --save` | Pull and switch the default sandbox container image |

## Quick start

Load the host's master `RUNBOX_TOKEN` and verify readiness:

```bash
export RUNBOX_TOKEN="$(sudo runbox token --raw)"
curl -fsS --retry 10 --retry-connrefused http://127.0.0.1:8099/ready
```

Run Python as `alice`, then download the generated file directly over the host fast-file channel:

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

## Group & multi-tenant isolation

When one host or cluster serves multiple backend systems—each with its own multi-tenant customers—Runbox separates boundaries cleanly across `Group -> Namespace -> Identity`:

- **Physical isolation per `Group`**: Each group owns an independent container pool, image (`full`, `toolbox`, `minimal`), CPU/memory limits, storage directory, and egress mode (`public_only` by default). Cooperating services targeting the same `Group` share its container pool; targeting an uncreated group returns `404 group_not_found`.
- **Unrestricted multi-tenant `Namespace` inside a group**: Tokens do not hard-lock `namespace` to the group name. A SaaS backend holds one `rb_<8hex>_<secret>` token for its group and passes `namespace="tenant_a"` + `identity="user_42"` per customer request.
- **Role-scoped tokens & zero-downtime rotation**: Mint tokens across four built-in roles (`superadmin`, `group_admin`, `group_runner`, `group_viewer`) via `/admin/`, `AdminClient`, or CLI, and rotate credentials online with `grace_seconds` so old and new tokens stay valid concurrently during rolling deploys:

```python
from runbox import AdminClient, Client, GroupNetworkMode, TokenRole

admin = AdminClient("http://127.0.0.1:8099", token=MASTER_TOKEN)

# 1. Create an isolated group (blocks RFC1918 & cloud metadata by default)
admin.create_group("uni-agent", image="full", cpus=4, memory_mb=4096,
                   network_mode=GroupNetworkMode.PUBLIC_ONLY)

# 2. Issue a least-privilege production backend token (data-plane only, no /admin access)
issued = admin.create_role_token(TokenRole.GROUP_RUNNER, groups=["uni-agent"], label="prod-backend")

# 3. Isolate SaaS tenants via namespace and inject per-exec scrubbed secrets
agent_box = Client("http://127.0.0.1:8099", token=issued["token"],
                   namespace="tenant_acme", identity="user_42")
res = agent_box.exec("python3 run_task.py", secrets={"OPENAI_API_KEY": "sk-live-..."})

# 4. Rotate with a 1-hour grace window (zero downtime during rolling restarts)
rotated = admin.rotate_token(issued["id"], grace_seconds=3600)
```

### Shared folders for agents

In Admin, open **Groups & Tokens → Groups → Shared files**. Mount `builtin` at `skills` in `children` mode to share read-only skills such as `skills/report` alongside writable user skills. Manage the same rules through `AdminClient`. See the [setup guide and SDK examples](docs/shared-directories.md). Upgrade the server, Workers, runtime image and SDK to v0.6.12 or later before enabling mounts.

## Connect an agent & SDKs

| SDK | Install | Stream in / out |
| --- | --- | --- |
| [Python](sdk/python) | `python -m pip install runbox-sdk` | `upload_stream` / `open_path` |
| [Node.js](sdk/node) | `npm install runbox-sdk` | `uploadStream` / `openPath` |
| [Go](sdk/go) | `go get github.com/xy200303/runbox/sdk/go@latest` | `Upload` / `OpenPath` |

Both `Client` and `AdminClient` connect to the unified `:8099` port by default. [SDK examples](https://runbox.xyun.dev/en/guide/clients) · [Spaces & tokens](https://runbox.xyun.dev/en/guide/tokens) · [Browser uploads](https://runbox.xyun.dev/en/guide/transfers)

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

For Python MCP support install `python -m pip install 'runbox-sdk[mcp]'`. [SDK method reference](docs/agent-api.md) · [Examples](examples/)

## Inspect runs and manage files

Open `/admin/` to review execution history, investigate failures and check node resources. Under **Workspaces**, open a workspace to browse folders, edit text in Monaco and manage multiple files at once. Uploads and downloads stream directly to the owning Worker under the active resource policy. [Admin guide](https://runbox.xyun.dev/en/guide/operations) · [AdminClient API](https://runbox.xyun.dev/en/guide/admin-api)

## Choose an image

| Variant | Pinned image | Best for |
| --- | --- | --- |
| minimal | `xy200303/runbox:v0.6.16-minimal` | Python, Node.js, Git, ripgrep and PDF text extraction |
| toolbox | `xy200303/runbox:v0.6.16-toolbox` | Native builds, testing, linting and TypeScript |
| full | `xy200303/runbox:v0.6.16` | [Typst, Chinese LaTeX and vector graphics](https://runbox.xyun.dev/en/guide/latex), LibreOffice, FFmpeg, Pandoc and scientific computing |

The variants share an identical API. Rolling tags are `latest-minimal`, `latest-toolbox`, and `latest`. [Installed tools](docs/toolchain.md) · [Deployment guide](https://runbox.xyun.dev/en/guide/deploy)

All three images include pip, uv, npm, pnpm, Pixi and mise. Run `uv tool install ruff` in a network-enabled workspace, then run `ruff --version` in a later request with the same identity. The full image also provides LibreOffice, FFmpeg and ffprobe. [Workspace installation examples](docs/toolchain.md#install-tools-without-root)

In `full`, run `typst compile note.typ note.pdf`, `typst compile note.typ note.svg` or `typst compile note.typ note.png` with the same workspace commands you already use. Typst 0.15.1 supports offline documents and `typst query`. Use `typst fonts --font-path ./fonts` for local fonts. Inkscape, ImageMagick, PyMuPDF, Pillow, CairoSVG and fontTools are also available.

Starting with `v0.6.8`, the full image supports Chinese LuaLaTeX documents, pseudocode, scientific units and additional publication fonts. [Font selection and examples](https://runbox.xyun.dev/en/guide/latex)

## Operate & scale out

Runbox has only two roles: `server` (single-host or cluster master) and `worker` (compute node). Any `server` can enroll additional `worker` hosts via `runbox cluster init --advertise https://box1.example.com:8099 --restart` (pause local container execution anytime with `runbox schedule off`). Give the SDK the HTTPS Server origin, token and identity. It detects cluster routing automatically and streams files and commands directly to the assigned host. `runbox relocate` live-migrates workspaces host-to-host without downtime. [Cluster guide](https://runbox.xyun.dev/en/guide/cluster)

## Performance and limits

In a 2-CPU, 2 GiB Linux container, the median warm short command took **3.09 ms** (and **3.61 ms** / **3.78 ms** across 10,000 / 300,000 source files). On an Ubuntu 24.04 (2 vCPU / 2 GiB) host, `exec.sock` streaming adds **0.46 ms** median overhead while bare-disk single-stream uploads and downloads reach **456.8 MiB/s** and **1047.5 MiB/s**.

[Results and limitations](https://runbox.xyun.dev/en/validation) · [25-page benchmark PDF](https://runbox.xyun.dev/reports/runbox_benchmark_report.pdf) · [Raw data and reproduction](docs/benchmarks/) · [Production checklist](docs/production.md)

## Development

Host daemon entrypoint: [cmd/runboxd](cmd/runboxd); CLI: [cmd/runbox](cmd/runbox); zero-port container executor: [cmd/runbox-exec](cmd/runbox-exec). Core modules live under [internal](internal) (`daemon`, `executor`, `cli`, `shared`), 3-OS host service adapters under `internal/cli/platform/{linux,darwin,windows}`, standalone client SDKs under [sdk](sdk), 3-OS package builder under [scripts/pkgbuild](scripts/pkgbuild), and bilingual docs under [website](website). Run `make check` before opening a pull request.

[Architecture](docs/architecture.md) · [Documentation](docs/README.md) · [Contributing](CONTRIBUTING.md) · [Report a security issue](SECURITY.md) · [MIT license](LICENSE)
