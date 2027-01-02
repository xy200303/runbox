# Changelog

## 0.6.18 — 2027-01-02

- Evaluate Runbox locally with [Sandbox Bench](https://aisandboxbench.com/methodology/), [Harbor](https://docs.harborframework.com/sandboxes/custom-sandboxes) and [Inspect AI](https://inspect.aisi.org.uk/sandboxes.html). `python evaluations/local.py` starts an isolated loopback instance, runs all three upstream harnesses without external model API keys, and verifies their reports and workspace cleanup. Install `evaluations/inspect` to use `--sandbox runbox` in Inspect AI tasks. See the [evaluation guide](evaluations/README.md).
- Redesign Admin (`/admin/`) with a minimal linear interface, Geist typography and five selectable OKLCH color palettes across light and dark modes. Consolidate open page tabs into the top bar, replace nested card chrome with flat surfaces and inline help popovers, and keep table columns horizontally scrollable on narrow viewports.
- Split the daemon, executor and Admin UI components into focused domain modules without changing wire contracts.

## 0.6.17 — 2027-01-02

- **Breaking** — Replace `max_output_bytes` with `max_output_tokens` in command, stream, session and job requests. Use `max_lines` and `max_tokens` instead of `max_bytes` for text reads. Update the server, execution image and SDKs together. Choose new limits in tokens rather than copying byte values. Signed transfers and server byte ceilings are unchanged.
- Keep interactive terminal output live and return the most recent lines or tokens in `output_preview` on exit. Set `log_on_overflow` in the WebSocket `start` message to save a transcript only when the buffer overflows. Set `output_log` to choose its path.
- Count tokens offline with `o200k_base`. Command previews contain the beginning of the output without extra markers. Check `output_truncated` and read `log_path` for the rest.
- Reject invalid session secrets before opening the requested output log so a failed validation cannot erase a previous run.

## 0.6.16 — 2027-01-02

- Keep slow and quiet calls open. `POST /v1/exec/stream` returns its headers before the command starts and sends `{"type":"heartbeat"}` after 10 quiet seconds. `POST /v1/exec` and session execution commit `200` after 2 seconds, write a newline every 10 seconds and report a later failure as `{"error":{...},"status":N}`. Terminals send WebSocket pings. Callers with a response-header timeout, such as `http.Transport.ResponseHeaderTimeout`, and idle proxies no longer cut off long commands.
- Remove the 30-second read timeout on a separate Admin listener so shared-file uploads can stream for longer than any fixed limit. Per-write deadlines still bound a stalled stream, terminal or Admin event reader without limiting how long a call may run. The host proxy now closes idle executor connections before the executor does, so a reused connection is never closed under a request.
- Remove the Go SDK's 6-minute default client timeout and the extra `timeout + 30s` limit in `Run`. Bound calls with a context. The Go, Python and Node.js SDKs skip heartbeats and raise late failures with their original status. Upgrade the server and SDKs together. See [long-running calls](docs/agent-api.md#long-running-calls).
- Add optional output limits to `POST /v1/exec`, `POST /v1/exec/stream`, session execution and `POST /v1/jobs`. `max_output_lines` and `max_output_bytes` bound inline output; when either is exceeded, Runbox saves the complete secret-scrubbed output to a workspace log and returns `log_path`, `output_lines`, `output_bytes`, `output_truncated` and `log_truncated`. `output_log` always saves the complete output to the given workspace path. Streaming commands stop emitting output events at the limit and return a bounded `output_preview`; jobs keep their ring buffer and expose the complete log instead. The Go, Python and Node.js SDKs send and decode the new fields. See [output limits](docs/agent-api.md#output-limits-and-logs).

## 0.6.15 — 2026-12-30

- Install Runbox in a dedicated Ubuntu 24.04 distribution on Windows with `.\install.ps1 -WSL2`. The installer sets up Docker Engine and the Linux Runbox service. Windows clients can use `http://127.0.0.1:38099` without Docker Desktop.
- Use `-Port` to select a free port and `-Image` to choose the sandbox image. The installer verifies package checksums, checks readiness from Windows and starts the distribution when the installing user signs in.
- The default Windows installation stays native. Existing Windows services, tokens and workspaces remain separate. Rerun the installer with `-WSL2` to update the WSL installation. See the [installation guide](https://runbox.xyun.dev/en/guide/quickstart).

## 0.6.14 — 2026-12-29

- Compile PDF, SVG and PNG files offline and query document metadata with Typst 0.15.1 in the full image. Use the [typesetting guide](https://runbox.xyun.dev/en/guide/latex) for Chinese and English fonts and workspace-local font examples.
- Add Long Cang handwriting and expose the bundled Fandol fonts to Typst and Fontconfig. Include Inkscape, ImageMagick, PyMuPDF and CairoSVG alongside Poppler, Pillow and fontTools. Discover the tools through `GET /v1/capabilities` and use the existing command and file interfaces.
- Keep the new document packages in `xy200303/runbox:v0.6.14`. The minimal and toolbox images retain their existing toolsets.
- Improve `runbox upgrade` discovery when GitHub or Gitee rate-limits anonymous API requests. Check the public release redirect first and fall back to the release APIs.

## 0.6.13 — 2026-12-29

- Install tools as the workspace user with pip, uv, npm, pnpm, Pixi and mise in every image. Installed commands stay on PATH across requests and container restarts when the workspace is retained.
- Use pip in Python virtual environments without forcing user-site installation. The configured Python package index also applies to uv.
- Compose video with FFmpeg and inspect media with ffprobe in the full image alongside LibreOffice. Discover the new tools through `GET /v1/capabilities`.
- Upgrade the runtime images to use these tools. See the [workspace installation and media examples](https://github.com/xy200303/runbox/blob/v0.6.13/docs/toolchain.md).

## 0.6.12 — 2026-12-28

- Manage shared group files and read-only workspace mounts in Admin or through the Go, Python and Node.js SDKs. Publish whole folders or share individual subfolders alongside private user files. Workers verify changed files before activating them.
- Upload, edit and extract shared ZIP archives in Admin. A group-wide administrator can publish assets without exposing a host path or granting write access to users.
- Preserve private files on path conflicts. Show which folders are read-only and allow users to copy their contents to private locations.
- Wait for the directory listing and permissions before allowing uploads so that slow initial responses cannot hide new files.
- Upgrade the controller, Workers, runtime images and SDKs together before enabling mounts. See the [shared folder guide](https://github.com/xy200303/runbox/blob/v0.6.12/docs/shared-directories.md).

## 0.6.10 — 2026-12-28

- Close live Admin event streams when the daemon begins shutting down so an open dashboard no longer delays upgrades. Active commands and transfers retain their normal shutdown window.
- Give the Windows service at least 45 seconds to stop. Longer configured shutdown timeouts receive an additional 15 seconds for cleanup. When an elevated upgrade fails, the original terminal now shows the underlying error.
- Avoid displaying a guessed port when the Windows service configuration is protected. Use `runbox status --url` with your service address to check readiness.
- **Upgrading from an older Windows version:** Close open Admin tabs before running `runbox upgrade`. The previous CLI and daemon handle this first upgrade. If you see only `exit status 1`, follow the [Windows troubleshooting steps](https://runbox.xyun.dev/en/guide/cli-config).

## 0.6.9 — 2026-12-28

- Check execution history, failure details, live resource usage and container readiness in Admin. Each node keeps its most recent 8,192 execution records in memory.
- Browse a workspace folder by folder, edit UTF-8 text in Monaco, and create, rename, copy, move or delete files and folders. File operations run with the workspace user's permissions. Uploads preserve existing files with the same name.
- Stream uploads and downloads through the existing file service. Admin issues a single-use signed URL for each request. Remote workspaces transfer data directly to the owning Worker. The 1 MiB editor limit does not apply to file transfers.
- Use the new [AdminClient operations](https://runbox.xyun.dev/en/guide/admin-api) in Go, Python and Node.js. Upgrade the Server and Workers together to enable the new Admin views and file operations. Browsers need HTTPS access to the advertised Worker addresses.

## 0.6.8 — 2026-12-27

- Compile Chinese documents with LuaLaTeX or XeLaTeX in the full image. The image includes `luatexja`, Zapf Dingbats metrics, `siunitx`, `algorithm2e`, `algorithm`, `algorithmic` and `algpseudocode`.
- Choose additional Noto CJK weights, AR PL UKai, TeX Gyre text and math families, EB Garamond, Linux Libertine, Inter, JetBrains Mono, Fira Code, Carlito and Caladea. The full image prebuilds LuaTeX font caches for new workspaces. The minimal and toolbox images keep their existing package sets.
- Discover `lualatex`, `kpsewhich`, `fc-list`, `fc-match` and `pdffonts` through `GET /v1/capabilities`. See the [typesetting guide](https://runbox.xyun.dev/en/guide/latex) for a complete example.
- Handle an empty release lookup when mirroring a new version to Gitee.

## 0.6.7 — 2026-12-27

- Run Windows service commands, configuration changes and upgrades from an ordinary PowerShell window. System installations request UAC approval when necessary. Checking for updates, running an up-to-date installation and using a per-user installation skip the prompt.
- Keep per-user configuration and logs under `%LOCALAPPDATA%\Runbox`. Report system service failures without starting a second daemon. Forward Join and Admin tokens through a restricted local pipe during CLI elevation.
- Restrict the default system `runboxd.env` to SYSTEM and Administrators. Reinstall or run `runbox start` with the new CLI to apply permissions to a legacy file. For Admin API calls from a regular terminal, provide `RUNBOX_TOKEN` and the appropriate Admin URL.
- Require a SHA-256 checksum for Windows upgrade packages. Surface configuration write and service restart failures, and honor `--no-restart` when reconfiguring after an upgrade.
- Mirror only host packages, install scripts and checksums to Gitee. Existing attachments are retained when retrying the mirror job.

## 0.6.6 — 2026-12-27

- Go, Python and Node clients discover cluster mode automatically and connect directly to Workers. Explicit proxy mode remains available. Concurrent calls share reusable routes only.
- Workspace moves now stage and verify the archive, record the ownership change and audit atomically, and activate the target before removing the source. The controller retries interrupted decisions. Upgrade the Server and Workers together before migrating workspaces.
- Group and Namespace filters now apply together before cluster aggregation and pagination. Existing assignments acquire their group from identity records or verified route requests.
- Keep containers when activity is unknown, recheck activity before eviction and release empty slots.
- Standardize Admin naming, split the access management UI, CLI, Node client, storage and container pool into smaller modules, and consolidate permission definitions.
- Add shared SDK contract fixtures, failure regressions, documentation and Docker stage checks. CI and releases remain manually triggered.

## 0.6.5 — 2026-12-26

- Introduce 3-tier **`Group -> Namespace -> Identity`** isolation and a **lock-free infrastructure authorization engine** (`sync/atomic.Pointer` snapshot + compile-time `CapMask uint64` bitflags + precompiled `gobwas/glob` matchers + `crypto/subtle.ConstantTimeCompare`):
  - Isolate distinct backend systems physically by `Group` (`/admin/v1/groups`, `X-Runbox-Group`, dedicated container pools, storage roots, and `404 group_not_found` on uncreated groups) while freeing `X-Runbox-Namespace` inside every group for unrestricted SaaS multi-tenancy.
  - Pair one Master `RUNBOX_TOKEN` with online structured **`rb_<8hex>_<secret>`** sub-tokens (`O(1)` lookup by public `rb_<8hex>` preview, 4 built-in roles: `superadmin`, `group_admin`, `group_runner`, `group_viewer`), **zero-downtime grace-period rotation** (`grace_seconds`), optional `RUNBOX_READONLY_TOKEN`, and an independent `rbj_...` cluster Join Token.
  - Support `HttpOnly` `HS256` JWT session cookies for the `/admin/` Admin UI alongside single-string `Bearer` SDK auth, and add transparent streaming reverse-proxy forwarding on cluster Servers so single-host and multi-host cluster SDK calls share identical initialization parameters.
- Harden container egress, secrets, and AI workload diagnostics:
  - Enforce **`public_only` safe egress by default** on group containers (blocking `RFC1918` private subnets and `169.254.0.0/16` cloud IAM metadata via Linux netns `rtnetlink` unreachable routes, then irrevocably dropping `CAP_NET_ADMIN` before `exec.sock` opens; `none` and `full` selectable per group).
  - Add per-execution ephemeral in-memory `secrets` injection with automatic `***` scrubbing across `stdout`, NDJSON streams, and background job logs.
  - Auto-size container `/dev/shm` from memory limits, clamp default scientific thread pools (`OPENBLAS`, `OMP`, `MKL`, `NUMEXPR`, `VECLIB`, `RAYON`), remount `/proc` with `hidepid=2` where supported, and report structured `termination_reason` (`oom_killed`, `timeout`, `pids_limit`, `canceled`) across Go, Python, and Node.js SDKs.
- Rebuild the embedded `/admin/` Admin UI on **`@base-ui/react`** + `@tanstack/react-table` + `sonner` with a split-screen login view, topbar `GroupPicker`, unified **Groups & Tokens** management (`Groups`, `Access Tokens` with `rb_<8hex>` previews and grace rotation, `Audit Log`), crisp 1px focus rings, and responsive mobile toast positioning.

## 0.6.4 — 2026-12-26

- Configure a dedicated Unix-socket Docker `HEALTHCHECK` (`runbox-exec -ping -socket /run/runbox-sock/exec.sock`) on host-managed `shared`, `dedicated`, and `ephemeral` sandbox containers so container dashboards (Docker CLI, 1Panel, Portainer) report `(healthy)` instead of probing `:8099` inside zero-port executors.
- Update default mainland China fallback registry mirrors (`docker.1ms.run`, `docker.1panel.live`, `hub.rat.dev`), replacing rate-limited or allowlist-restricted mirrors.
- Avoid spurious `/admin/v1/nodes` requests during `runbox status` on single-host servers, keep `runbox doctor` hints within 80-column terminals, preserve worker error details during cluster live workspace migration, and update Chrome Admin UI acceptance checks for `rbj_` cluster join tokens.

## 0.6.1 — 2026-12-26

- Adopt a terminal-native **ANSI Base16 semantic palette** in `runbox` CLI (`runbox setup`, `runbox status`, `runbox doctor`, `runbox token`) so prompt titles, selected options, and inputs stay crisp and high-contrast across both dark and light terminals—including Windows ConPTY, PowerShell, VS Code Terminal, and SSH sessions without OSC 11 background probing.
- Stream **Docker's native multi-layer pull progress bars** directly in `runbox pull`, `runbox setup`, and `runbox upgrade` (passing the host terminal TTY through to system `docker pull` when available and rendering multi-line per-layer progress over the Docker Engine socket otherwise, while preserving automatic registry mirror fallback).
- Simplify mainland China package distribution in `deploy/install.sh`, `deploy/install.ps1`, and `runbox upgrade` to stream full single-file packages and `SHA256SUMS` directly from Gitee Release CDN (`foruda.gitee.com`), removing the multi-part `packages` branch chunking layer.
- Harden Linux `.deb`/`.rpm` package installation and upgrades: allow fresh volume initialization on empty pre-created `/var/lib/runbox/{state,workspaces}` skeleton directories, preserve `/etc/runbox/runboxd.env` non-interactively via `dpkg --force-confdef/--force-confold`, bind `/dev/tty` stdin during piped `curl ... | sudo sh` installs, and verify `/health` readiness on `runbox start`/`restart`.
- Restructure the [official bilingual documentation](https://runbox.xyun.dev) into a 6-chapter collapsible monograph hierarchy (`1.` -> `1.1` -> `1.1.1`) across 36 pages with complete Sandbox Data API, Management Admin API, CLI/configuration references, and 4-language (`Python`, `Node.js`, `Go`, `cURL`) examples.

## 0.6.0 — 2026-12-25

- Consolidate Runbox onto a **single port (`:8099`)** and **one Master `RUNBOX_TOKEN`**: `:8099` serves `/v1/*`, `/mcp`, presigned transfers, and the `/admin/` Admin UI together by default (retaining optional `RUNBOX_ADMIN_ADDR` for physical port separation). Remove `RUNBOX_ADMIN_TOKEN`, `admin.sock`, `admin.bootstrap`, `RUNBOX_RESTORE_TOKEN`, `RUNBOX_JOIN_KEY`, and the 4th `controller` role in favor of two clean roles: **`server`** (single-host or cluster master) and **`worker`** (cluster compute node).
- Introduce **"1 `RUNBOX_TOKEN` = 1 Isolated Business Space"** (`SpaceSpec`): multiple backend services share a sandbox simply by sharing the same `RUNBOX_TOKEN`, while issuing a business space token (`runbox token create bi --dir /data/bi --isolated --image full --cpus 4 --memory 4096` or via `:8099/admin/`) binds an isolated host `workspace_dir`, dedicated container pool, image tier, CPU/memory limits, `idle_ttl`, and retention directly to that token—with zero extra `Namespace` or `Group` headers required in Go, Python, or Node.js SDK calls.
- Remove internal Ed25519 JWT signing (`internal/execauth`) and container TCP port bindings across all platforms: `runbox-exec` listens exclusively on a `0700` (`root:root`) `/run/runbox-sock/exec.sock` inside containers. Linux hosts connect directly via bind-mounted UDS; Windows and macOS hosts stream persistent HTTP/1.1 Keep-Alive and WebSocket connections directly over Docker Engine's hijacked `vsock` / `\\.\pipe\docker_engine` stream (`runbox-exec --dial`), preserving zero published container ports and full `--network=none` support on all 3 OSes.
- Ship full 3-platform host support across **Linux** (`systemd`, `.deb`/`.rpm`), **macOS** (`launchd`, Intel & Apple Silicon `.tar.gz`, automatic Docker Desktop / OrbStack / Colima socket discovery), and **Windows** (`RunboxDaemon` Windows Service, `\\.\pipe\docker_engine`, x64 & ARM64 `.zip`, and `deploy/install.ps1`), organized into per-platform adapter packages (`internal/cli/platform/{linux,darwin,windows}` and `deploy/{linux,darwin,windows}`).
- Refactor the Go codebase into four AST-enforced multi-binary partitions (`internal/{daemon,executor,cli,shared}` verified by `internal/arch_test.go`) with strict Domain-MVC modules under `internal/daemon/module/{auth,policy,pool,transfer,cluster}`, and extract `sdk/go` into a standalone pure-Go (`CGO_ENABLED=0`) submodule (`github.com/xy200303/runbox/sdk/go/runbox`, tagged `sdk/go/v0.6.0`) carrying zero daemon or database dependencies.
- Upgrade `runbox` CLI with **Charm TUI** (`huh` arrow-key wizard, `bubbles/progress` gradient progress bars, `lipgloss` status/doctor/token cards), automatic existing-installation detection for lossless in-place upgrades (`install.sh`, `install.ps1`, and `runbox upgrade`), and automatic inspection of `RegistryConfig.Mirrors` so system Docker mirrors are always reused directly first.
- Expand the [official bilingual documentation](https://runbox.xyun.dev) with plain-language guides, a full cross-language SDK method matrix, complete Sandbox Data API (`/v1/*`, WebSocket PTY, NDJSON streaming, and all 16 `/mcp` tools) and Management Admin API (`/admin/v1/*`) references, a `runbox` CLI / `runboxd.env` / Prometheus metrics manual, and runnable Python, Node.js, Go, and cURL examples across every workflow.

## 0.5.1 — 2026-12-25

- Add mainland China package distribution via Gitee CDN (`xiaoyun2003/runbox`, `packages` branch 7 MiB SHA-256-verified chunks with automatic GitHub Release fallback), Aliyun Docker Engine auto-installation, and real-time download progress bars across `deploy/install.sh`, `runbox pull`, and `runbox setup`.
- Support custom business and Admin listen ports (`--port` / `--admin-port` on `install.sh`, `runbox setup`, `runbox mode`, `runbox cluster init`, and `runbox join`) with bare numeric port normalization and automatic TCP port-conflict detection in the interactive wizard.
- Add `runbox mirror` (non-destructively merging mainland China Docker Hub `registry-mirrors` into `/etc/docker/daemon.json` without overwriting `runtimes.runsc`) and automatic pull-through registry mirror fallback (`RUNBOX_IMAGE_MIRRORS`) with stall detection and image re-tagging in `runboxd` and `runbox pull`.
- Publish the full 25-page [v0.5.0+ architecture benchmark report](https://runbox.xyun.dev/validation) (14 figures, 29 tables, and 7 SHA-256-verified evidence datasets covering `exec.sock` proxy overhead, `:8099` bare-disk throughput, sleeping `dedicated` zero-wakeup transfers, `ephemeral` warm-pool speedup, and SQLite live workspace migration).

## 0.5.0 — 2026-12-25

- Split host management and container execution into `runbox` (host operations CLI and `.deb`/`.rpm` system package), `runboxd` (host `systemd` daemon), and `runbox-exec` (stateless container executor listening only on bind-mounted Unix Domain Socket `exec.sock`).
- Add a bilingual (`简体中文` / `English`) interactive setup wizard (`deploy/install.sh` and `runbox setup` / `runbox mode`) with optional one-click Docker Engine installation, direct `runbox` service lifecycle management (`start`, `stop`, `restart`, `status`, `logs`, `token --raw`), and unattended `-y` automation flags.
- Orchestrate a 3-tier local Docker container pool on each host: `shared` warm multi-tenant containers (`0700` per-identity isolation), `dedicated` per-identity containers with automatic idle reaping and Wake-on-Traffic, and `ephemeral` one-shot containers supporting `--network=none`, optional gVisor (`runsc`), and a pre-warmed stateless container pool. Automatically pull the matching `full` sandbox image on first host startup.
- Keep a single host business port (`:8099`) with zero-buffer UDS streaming for commands, sessions, jobs, text edits, WebSocket terminals, and `/mcp`, while serving `/v1/transfers` (`Presign`), `/v1/path`, `/v1/files/batch`, `/v1/archive`, and `/v1/workspace` directly on host disk without waking sleeping containers.
- Support zero-dependency multi-host clusters with `--role=primary` backed by built-in SQLite and in-memory state (schedulable by default, toggled live via `runbox schedule on|off`), one-command lossless promotion from standalone (`runbox cluster init`, automatically adopting existing local workspaces), multi-primary HA on PostgreSQL and Redis, and host-to-host streaming workspace live migration (`POST /admin/v1/nodes/:id/migrate` and `runbox relocate`).
- Add per-client container tier selection (`WithIsolation`, `WithStatelessEphemeral` / `with_isolation` / `withIsolation`), single-use `one_shot` route handling, and workspace migration APIs across the Go, Python, and Node.js SDKs and Runbox Admin.

## 0.4.1 — 2026-12-23

- Upload and download directly from a browser using single-use, short-lived URLs. Issue a link with `Client.Presign` in Go or `Client.presign` in Python and Node.js. The business token and Worker JWT stay on your backend. Existing transfer credentials still work.
- Use `Client` for sandbox requests and `AdminClient` for management. The embedded UI, build targets and configuration now use the Admin name. `RUNBOX_ADMIN_UI_ENABLED` takes precedence over the older `RUNBOX_CONSOLE_ENABLED` setting.
- Follow a report from source to PDF in the new [architecture guide](https://runbox.xyun.dev/en/guide/architecture). The bilingual documentation includes diagrams, SDK initialization, token selection, file editing and troubleshooting.
- Download the expanded [benchmark report](https://runbox.xyun.dev/en/validation) with 12 figures, 25 tables and reproducible samples. It measures the v0.4.0 development build. Presigned transfers are covered by separate integration tests.

Upgrading from v0.4.0 keeps the existing database and workspaces. Update the server and SDK together to use [presigned URLs](https://runbox.xyun.dev/en/guide/transfers).

## 0.4.0 — 2026-12-22

This release requires matching SDKs, a new database and a fresh data volume. Back up your instance and export files before switching.

- Replace API keys with business and management tokens. Keep one stable identity, with an optional namespace, across token rotations.
- Upload to an exact relative path with `PUT /v1/path`. Batch uploads and command attachments use an ordered path manifest. Linux file operations run under the workspace UID.
- Run concurrent commands and transfers by default. Configure resource budgets, cleanup, queueing and volume thresholds in Runbox Admin. Delegated Linux hosts can enforce identity cgroup and network policies.
- Reuse shell, Python or Node interpreter sessions through HTTP, MCP or any SDK.
- Deploy a Controller with PostgreSQL and Redis. Enroll Workers using a shared join token, route SDK traffic directly and recover an offline volume with a single-use grant.
- Integrate the management listener through OpenAPI or the Go, Python and Node management clients.

[Upgrade guide](https://github.com/xy200303/runbox/blob/v0.4.0/docs/migration.md) · [Performance and security report](https://runbox.xyun.dev/en/validation)

## 0.3.0 — 2026-12-21

Runbox now supports interactive agent workflows across the Go, Python and
Node.js SDKs. Upgrade the runner and SDKs together to use the new endpoints.

- Read UTF-8 text by line or byte offset, replace files, apply exact edits
  and check or apply unified diffs. Callers coordinate concurrent writes.
- Stream command output over NDJSON, run background jobs with incremental logs
  and cancellation, or open interactive Linux terminals over WebSocket.
- Connect MCP clients through Streamable HTTP at `/mcp`. File uploads and
  downloads still use streaming HTTP. Use `rg` and other standard CLI tools
  through command execution for search.
- Choose a minimal image for file and code tasks, toolbox for native builds
  and linting, or full for Chinese LaTeX, Office and scientific computing.
  For source builds, use `deploy/Dockerfile.full`, `deploy/Dockerfile.toolbox`
  or `deploy/Dockerfile.minimal`. The Compose file remains at the root.
- Update the Go networking dependency to address
  [GO-2026-7052](https://pkg.go.dev/vuln/GO-2026-7052).
- Publish the [Astro documentation](https://runbox.xyun.dev/guide/agent) and
  [performance and security report](https://runbox.xyun.dev/validation),
  including the PDF, LaTeX sources and raw measurements.

## 0.2.5 — 2026-11-05

- Images are published to Docker Hub (`xy200303/runbox`) instead of GHCR, so
  pull commands no longer carry a registry host and anonymous pulls no longer
  depend on GitHub Packages visibility. CI reads `DOCKERHUB_USERNAME` and
  `DOCKERHUB_TOKEN` repository secrets; the existing tag layout (`latest`,
  `latest-minimal`, `latest-toolbox`, `vX.Y.Z*`) is unchanged.

## 0.2.4 — 2026-11-01

Security and operability fixes found by an adversarial test pass.

- New [`scripts/benchmarks/`](https://github.com/xy200303/runbox/tree/025485c99a45e6fdafd0a559f6bbc2fd921a16d7/scripts/benchmarks) harnesses publish 140 adversarial checks
  (security, deep attacks, obfuscation and nested scripts) plus a performance
  bench; results are rendered at <https://runbox.xyun.dev/validation> and in
  [docs/validation.md](docs/validation.md).
- Sandbox commands default to the Tsinghua PyPI mirror and npmmirror for npm.
  The image bakes `/etc/pip.conf` and `/etc/npmrc` because the command
  environment is rebuilt from an allowlist and does not inherit image `ENV`.
  `RUNBOX_PIP_INDEX` / `RUNBOX_NPM_REGISTRY` override them per deployment;
  `PIP_MIRROR` / `NPM_MIRROR` build args change the image default.
- The UID pool now defaults to `20000..62000` (was `20000..20100`) and a UID is
  released when its workspace is deleted or expires. Before this, the 101st
  distinct identity failed with `uid_exhausted` forever, because neither
  `DELETE /v1/workspace` nor the retention sweep removed the mapping.
- Releasing a UID first kills every process still running as that UID, so a
  recycled UID cannot inherit daemons left behind with `setsid` or `nohup`.
- `state/` is now `0700` and `runbox.db` (plus `-wal`/`-shm`) is `0600`; the
  workspace root is `0711`. Sandbox identities could previously read the whole
  identity table (namespace, principal, UID) and enumerate every identity key.
- A workspace over its quota could not be cleaned up, because `rm` is itself a
  command and every command returned `409 quota_exceeded`. New
  `DELETE /v1/path?path=...` removes one path without running a command, and the
  `409` message now names both entry points.
- A command containing a NUL byte returns `400 bad_request` instead of
  `500 internal`.

## 0.2.3 — 2026-11-01

- `full` is now built on `toolbox`, so the default image can compile native
  Python and Node extensions. Its amd64 download grows from ~485 MB to ~600 MB.
- Image sizes in the docs are the published download size rather than an
  earlier `du` measurement: `minimal` ~170 MB, `toolbox` ~285 MB, `full` ~600 MB.
- The Go, Python and Node SDKs stream uploads. Pass a reader, an open file or an
  incoming request body and the client forwards it as it arrives, using
  `Transfer-Encoding: chunked` when the length is unknown. `FileUpload` accepts a
  `stream` in Python and Node; Go already took an `io.Reader`.
- New streaming downloads: `OpenArchive` (Go), `open_path` / `open_archive` /
  `download_path_to` (Python), `openPath` / `openArchive` / `downloadPathTo`
  (Node), so an HTTP handler forwards a body instead of writing a temp file.
- Python and Node gained the operational calls Go already had: `ready`,
  `metrics`, and `wait_ready` / `waitReady`.
- Fixed a compile error in the Go `DownloadToFile` (wrong arity from
  `DownloadPathTo`).
- Streaming downloads now carry ranges and response metadata: Go
  `OpenPathWithOptions` returns `PathMeta` (name, size, content type) and takes
  a byte range, Node `openPathStream` returns the same alongside the stream, and
  Python gained `iter_path` / `iter_archive` for framework responses.
- The SDK READMEs now cover identity, exec, uploads, path downloads, streaming
  forwarding recipes and error codes instead of one snippet each.
- Release notes are cut from `CHANGELOG.md` by `.github/workflows/release.yml`,
  so the tag page matches the changelog; a tag without a section falls back to
  generated notes.

## 0.2.2 — 2026-10-31

- Renamed `RUNBOX_MAX_INPUTS` to `RUNBOX_MAX_ATTACHMENTS` and the capabilities
  field `max_inputs` to `max_attachments`.
- `POST /v1/files` now accepts only the `file` field; use
  `POST /v1/files/batch` for multiple files.
- Documented `GET /v1/archive` as the batch download entry and the matching SDK
  methods (`DownloadArchive`, `download_archive`, `downloadArchive`).
- Publish the `toolbox` image alongside `full` and `minimal`, and document
  one-line `docker pull`/`docker run` commands plus SDK integration rules.

## 0.2.1 — 2026-10-31

Security patch release.

- Build with Go 1.26.10 and upgrade `golang.org/x/net`, `x/crypto`, `x/sys` and
  `quic-go` to versions that fix the advisories reported by `govulncheck`
  (GO-2026-6605 through GO-2026-6809 and the HTTP/3 QPACK issues).
- Add `security.yml`: `govulncheck`, `npm audit` and a Trivy critical scan on
  push and weekly; add Dependabot for Go, npm, pip, Actions and Docker.
- Container publishing now emits SBOM and provenance attestations.

## 0.2.0 — 2026-10-31

- Removed the immutable `keep/` archive, `POST /v1/files/{id}/keep`,
  `RUNBOX_KEEP_BYTES` and the `?purge` parameter. Callers download what they
  need and persist it themselves.
- Files are addressed by workspace-relative path. Uploads return `path`, exec
  outputs include `path`, and `GET /v1/files/{id}`, the exec `inputs` field and
  the `rbx_` file-id format were removed.

## 0.1.0 — 2026-10-31

Initial extraction from the property-management platform's sandbox module.

- HTTP runner (`runboxd`) with `/v1/exec`, `/v1/files`, `/v1/path`,
  `/v1/list`, `/v1/workspace`, `/v1/capabilities` and `/health`.
- Gin-based HTTP layer with streaming multipart uploads, Range and HEAD
  downloads, and JSON errors for unknown routes and methods.
- SQLite state store (GORM, pure-Go driver) for identities and UID assignments.
- Batch file upload (`POST /v1/files/batch`) and tar archive downloads
  (`GET /v1/archive`) for intermediate files and directories.
- Per-identity workspace, persisted UID assignment and per-identity
  serialization.
- Upload, download, path download, directory listing and workspace deletion.
  Delivered files are downloaded by the caller; there is no second long-term
  copy inside Runbox.
- Bounded stdout/stderr capture, output caps, workspace quota, configurable
  concurrency, timeouts and retention.
- Timeouts kill the command's process group; deployments grant `CAP_KILL`, and
  the runtime images use tini as PID 1 to reap the killed tree.
- Symlink-aware path resolution and workspace subdirectory repair.
- Minimal command environment; no server secret leakage.
- Go, Python and Node SDKs.
- No compatibility layer: canonical `X-Runbox-*` identity headers only,
  `RUNBOX_*` environment only.
- Unified identity model: single token (`X-Runbox-Identity`) or scoped
  namespace + principal (`X-Runbox-Namespace`/`X-Runbox-Principal`), both
  normalized to a canonical SHA-256 key. Ambiguous/partial identities are
  rejected. Identity metadata is stored in `state/runbox.db`.
- Versioned file IDs: `rbx_` + (version, identity key, kind, path); removed in
  0.2.0 in favor of workspace-relative paths.
- Authentication is Bearer-only (`Authorization: Bearer`); `X-API-Key` is
  rejected.
- Single-container, multi-identity design (dify-sandbox shape) with a
  per-identity file isolation layer: workspace, quota and symlink-safe paths.
- Fail-closed Linux capability check; `RUNBOX_ALLOW_MISSING_CAPS` is a
  development-only override.
- `/ready` storage readiness and `/metrics` Prometheus counters.
- Bounded command length and attachment count (`RUNBOX_MAX_COMMAND_BYTES`,
  `RUNBOX_MAX_ATTACHMENTS`).
- Graceful shutdown cancels in-flight commands after the configured budget.
- Fuzz tests for paths and identities; boundary tests for nested outputs, output
  caps, upload overwrite, concurrent identities and readiness.
- Full image with LibreOffice/Python/Node and a minimal image.
- Read-only compose deployment with dropped capabilities and resource limits.
- Bilingual README, API/architecture/security/deployment/migration docs,
  Go/Python/curl examples and CI.
- Go, Python and Node SDKs under `sdk/`.
- Static product website under `website/`, deployed to `runbox.xyun.dev`.
- GitHub Actions for CI, multi-arch container images, SDK releases and Pages.
