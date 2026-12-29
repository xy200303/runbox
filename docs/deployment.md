# Deployment

Upgrades from v0.4.x or v0.5.x to v0.6.0 keep the existing database and workspace directory layout. Follow the [cutover checklist](migration.md) for an existing installation.

## Native 3-OS installation (`Linux` / `macOS` / `Windows`)

Recommended production deployments install Runbox natively on each host with Docker Engine (or Docker Desktop) running:

```bash
# Linux (.deb / .rpm) & macOS (Intel / Apple Silicon) — Global GitHub
curl -fL --progress-bar https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh -o install.sh && sudo sh install.sh

# Linux & macOS — Mainland China mirror (Gitee)
curl -fL --progress-bar https://gitee.com/xiaoyun2003/runbox/raw/main/deploy/install.sh -o install.sh && sudo sh install.sh
```

```powershell
# Windows (x64 / ARM64, PowerShell)
irm https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.ps1 -OutFile install.ps1; .\install.ps1
```

### Optional Windows installation in WSL2

Use the PowerShell installer with `-WSL2` for a standalone service managed by the current
Windows account. The default installer still uses the Windows service and Docker Desktop.
Choose one of these paths for a new install. The WSL2 path can also coexist with an existing
Windows installation on a different port. It leaves the original service, tokens and data in place.

Run the following in PowerShell for a WSL2 installation. The example uses the full
image. Add `-Image minimal` for a smaller sandbox, or `-Mirror cn` for the China mirrors.

```powershell
irm https://github.com/xy200303/runbox/releases/download/v0.6.15/install.ps1 -OutFile install.ps1
.\install.ps1 -WSL2
Invoke-RestMethod http://127.0.0.1:38099/ready
wsl.exe -d Runbox --cd / --exec /usr/bin/runbox status
```

The installer can request administrator approval to enable WSL. If Windows requires a
restart, reboot and repeat the command from the same account. Hardware virtualization
must be available. Use `wsl --update` if the installed WSL lacks systemd support.
The installer verifies [Ubuntu Base](https://cdimage.ubuntu.com/ubuntu-base/releases/24.04/release/SHA256SUMS)
and the Runbox Debian package with SHA-256. Ubuntu's signed package repositories supply
the Docker Engine (`docker.io`). Leave Docker Desktop integration disabled for `Runbox`.

```text
Windows Agent Hub -> http://127.0.0.1:38099 -> WSL2 Runbox (Ubuntu 24.04)
                                                runboxd -> /var/run/docker.sock -> dockerd
                                                /var/lib/runbox -> Linux workspaces and state
```

- Set the Windows client's URL to `http://127.0.0.1:38099`. The Admin UI is at
  `http://127.0.0.1:38099/admin/`. If another service owns that port, pass
  `-Port 38100` and adjust the URLs. The listener uses loopback. The installer
  checks `/ready` from Windows as well as from Ubuntu. Check [WSL localhost forwarding](https://learn.microsoft.com/windows/wsl/networking)
  if only the Windows check fails.
- The dedicated distribution lives in `%LOCALAPPDATA%\Runbox\WSL`. Its Linux filesystem
  stores `/etc/runbox/runboxd.env`, the database, the pool and the workspaces.
  A separate installation has a separate token. Keep the master token on the backend.
  Use the Linux CLI to issue a scoped token for the Agent Hub.
- The installer enables Docker and Runbox under systemd and registers `RunboxWSL` under
  `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`. An idle foreground command keeps
  the distribution running after sign-in because [systemd alone cannot keep WSL alive](https://learn.microsoft.com/windows/wsl/systemd).
  This mode is intended for a logged-in user. An unattended host can use native Linux.
- Rerun the updated installer with `-WSL2` to update the Linux package. The installer
  preserves the existing port and image tier unless explicitly overridden. Use `-Force`
  to reinstall. Windows CLI commands still target the native installation.
- To disable automatic startup, disable `RunboxWSL` in Windows Startup Apps. Use
  `wsl.exe --terminate Runbox` to end that distribution after saving work. Unregistering
  it would delete its entire filesystem. Back up the distribution before removing it.

```powershell
wsl.exe -d Runbox --cd / --exec /usr/bin/runbox restart
wsl.exe -d Runbox --cd / --exec /usr/bin/runbox logs -n 30
# Load the master token into this trusted PowerShell session without printing it.
$env:RUNBOX_TOKEN = wsl.exe -d Runbox --cd / --exec /usr/bin/runbox token --raw
```

### Native Linux service management

```bash
# Reconfigure listen ports or enable China Docker Hub mirrors anytime
sudo runbox mode standalone --port 18099 --admin-port 18100 --restart
sudo runbox mirror --reload

# Promote an existing standalone host in-place to a SQLite cluster Primary (preserves all workspaces)
sudo runbox cluster init --advertise https://node1.example.com:8099 --restart
sudo runbox join-command

# Enroll an additional Worker host (interactive when flags are omitted)
sudo runbox join https://node1.example.com:8099 \
  --token rbj_... \
  --advertise https://node2.example.com:8099 \
  --restart
```

Manage the daemon without touching `systemctl` or raw env files: `sudo runbox start|stop|restart|status|logs -f`, `sudo runbox setup`, `sudo runbox mode`, `sudo runbox schedule on|off`, and `sudo runbox token --raw`.

Build all 8 packages across Linux (`.deb`, `.rpm`), macOS (`.tar.gz`), and Windows (`.zip`) directly from source (`CGO_ENABLED=0`):

```bash
make package
# Outputs dist/packages/* (including SHA256SUMS)
```

Use `sudo runbox doctor` to inspect Docker connectivity, gVisor (`runsc`) availability and image status, `sudo runbox pull minimal --save` to switch the default pool image variant, and `sudo runbox relocate --from <node_id>` to live-migrate workspaces to another host.

### Optional gVisor (`runsc`) runtime for `ephemeral` containers

When gVisor (`runsc`) is installed on the host, enable Unix Domain Socket creation on the bind-mounted `/run/runbox-sock` directory in `/etc/docker/daemon.json`:

```json
{
  "runtimes": {
    "runsc": {
      "path": "/usr/local/bin/runsc",
      "runtimeArgs": ["--host-uds=create"]
    }
  }
}
```

Reload Docker (`sudo systemctl reload docker`) and verify with `sudo runbox doctor`.

## Image variants

All v0.5.0 variants share the same API and include both `/usr/local/bin/runbox-exec` (used by the host container pool over `exec.sock`) and `/usr/local/bin/runboxd` (for standalone single-container deployments). See the [Linux toolchain](toolchain.md) for a detailed package list.

| Target | Contents | Use |
|---|---|---|
| `full` (default) | Toolbox plus Typst, TeX Live, CJK fonts, Inkscape, ImageMagick, Pandoc, LibreOffice and scientific Python | Offline publishing, vector graphics, document conversion and data analysis |
| `minimal` | Debian 12 slim, Git, ripgrep, Python, Node.js and Poppler | Code, text and PDF extraction |
| `toolbox` | Minimal plus native build tools, Git LFS, pytest, TypeScript and formatters | Compilation and testing |

### Build from source

Run one of these commands from the repository root with BuildKit enabled:

```bash
docker build -f deploy/docker/Dockerfile.minimal -t runbox:minimal .
docker build -f deploy/docker/Dockerfile.toolbox -t runbox:toolbox .
docker build -f deploy/docker/Dockerfile.full -t runbox:latest .
```

The corresponding Make targets are `docker-minimal`, `docker-toolbox` and
`docker-full`. `make docker` builds `full`. Make tags the images with
the version and `latest`, appending `-minimal` or `-toolbox` as appropriate.

All variants use [the common package installer](../deploy/docker/install/minimal.sh).
The two development images also run [the toolbox installer](../deploy/docker/install/toolbox.sh).
BuildKit mounts these files only during installation. The
[full Dockerfile](../deploy/docker/Dockerfile.full) adds office, data and TeX packages.
Each variant copies the runner binary last so a code change can reuse the
package layers.

The [manual release workflow](../CONTRIBUTING.md#releases) publishes these multi-architecture tags.

```text
xy200303/runbox:latest
xy200303/runbox:latest-minimal
xy200303/runbox:v0.6.0
xy200303/runbox:v0.6.0-minimal
xy200303/runbox:v0.6.0-toolbox
```

Pin a version tag or digest in production.

### Package mirrors

Commands run with a rebuilt environment, so image `ENV` never reaches pip or
npm. The image therefore bakes the settings into files:

| File | Default | Read by |
| --- | --- | --- |
| `/etc/pip.conf` | `https://pypi.tuna.tsinghua.edu.cn/simple` | `pip` |
| `/etc/npmrc` | `https://registry.npmmirror.com` | `npm` |

TUNA does not mirror the npm registry, so npm defaults to npmmirror. Override
per deployment without rebuilding:

```bash
docker run ... -e RUNBOX_PIP_INDEX=https://pypi.org/simple                -e RUNBOX_NPM_REGISTRY=https://registry.npmjs.org
```

The runner sets `PIP_INDEX_URL` for pip, `UV_DEFAULT_INDEX` for uv and
`NPM_CONFIG_REGISTRY` for npm and pnpm. Without an override, uv uses
its own default index. To change the pip and npm image defaults, rebuild with
`--build-arg PIP_MIRROR=... / NPM_MIRROR=...`.

The image build also downloads pinned Linux archives from GitHub Releases
(uv, Pixi and mise) and the npm registry (pnpm). Their SHA-256 digests are
checked in [the installer](../deploy/docker/install/package-managers.sh).
The runtime mirror settings do not redirect these downloads.

### Restricted networks

Use these mirrors for Go, npm, pip, and apt packages during image builds:

```bash
docker build -f deploy/docker/Dockerfile.full \
  --build-arg GOPROXY=https://goproxy.cn,direct \
  --build-arg APT_MIRROR=mirrors.aliyun.com \
  --build-arg PIP_INDEX=https://pypi.tuna.tsinghua.edu.cn/simple \
  --build-arg NPM_REGISTRY=https://registry.npmmirror.com \
  --build-arg PIP_MIRROR=https://pypi.tuna.tsinghua.edu.cn/simple \
  --build-arg NPM_MIRROR=https://registry.npmmirror.com \
  -t runbox:latest .
```

`PIP_INDEX` / `NPM_REGISTRY` configure build-time installs; `PIP_MIRROR` /
`NPM_MIRROR` configure what sandbox commands use at run time.

For Docker Hub rate limits, configure a registry mirror in
`/etc/docker/daemon.json`, for example:

```json
{"registry-mirrors": ["https://registry.cn-hangzhou.aliyuncs.com"]}
```

## Single-container Docker mode (CI / testing)

For disposable CI environments without the host container pool (`RUNBOX_POOL_ENABLED=false`), `runboxd` can also run inside a single container:

```bash
export RUNBOX_TOKEN="$(openssl rand -hex 32)"
docker run -d --name runbox \
  -p 127.0.0.1:8099:8099 \
  -e RUNBOX_TOKEN \
  -e RUNBOX_POOL_ENABLED=false \
  -v runbox-workspace:/workspace \
  --read-only \
  --tmpfs /tmp:rw,exec,nosuid,size=1g \
  --cap-drop ALL \
  --cap-add CHOWN --cap-add FOWNER --cap-add SETUID --cap-add SETGID --cap-add DAC_OVERRIDE --cap-add KILL \
  --security-opt no-new-privileges:true \
  --memory 2g --cpus 2 --pids-limit 256 \
  --restart unless-stopped \
  runbox:latest
```

The single `:8099` port serves `/v1/*`, `/mcp`, and `/admin/` authenticated with the same Master `RUNBOX_TOKEN`. Set `RUNBOX_ADMIN_UI_ENABLED=false` for API-only management or `RUNBOX_ADMIN_ADDR=127.0.0.1:8100` for a separate management port.

## TLS and reverse proxy

Prefer a reverse proxy so certificate reloads and access policy stay outside
the runner.

In the Nginx HTTP context, use the following configuration for a trusted backend.

```nginx
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      '';
}
server {
    listen 443 ssl;
    server_name sandbox.example.com;
    ssl_certificate     /etc/ssl/fullchain.pem;
    ssl_certificate_key /etc/ssl/privkey.pem;

    client_max_body_size 200m;

    location / {
        proxy_pass http://127.0.0.1:8099;
        proxy_http_version 1.1;
        proxy_request_buffering off;   # stream multipart uploads
        proxy_buffering off;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        proxy_read_timeout 400s;      # > RUNBOX_MAX_TIMEOUT
        proxy_send_timeout 400s;
        proxy_set_header X-Request-Id $request_id;
    }
}
```

Caddy:

```caddyfile
sandbox.example.com {
    request_body {
        max_size 200MB
    }
    reverse_proxy 127.0.0.1:8099 {
        transport http {
            read_timeout 400s
            write_timeout 400s
        }
    }
}
```

A backend authorizing end users must discard incoming identity and authorization headers and set its own business token, `X-Runbox-Identity` and optional `X-Runbox-Namespace`. A cluster client resolves that identity at the Controller and sends its short-lived access token directly to the advertised HTTPS Worker endpoint. Preserve that token at the Worker proxy.

In-process TLS is also available:

```bash
RUNBOX_TLS_CERT=/certs/fullchain.pem RUNBOX_TLS_KEY=/certs/privkey.pem runboxd
```

## Kubernetes

Runbox needs to run as root and hold `CHOWN`, `FOWNER`, `SETUID`, `SETGID` and
`DAC_OVERRIDE` to assign per-identity UIDs. Everything else can stay locked
down:

```yaml
spec:
  securityContext:
    runAsUser: 0
  containers:
    - name: runbox
      image: registry.example.com/runbox:0.4.0
      env:
        - name: RUNBOX_TOKEN
          valueFrom: {secretKeyRef: {name: runbox, key: token}}
        - name: RUNBOX_ROOT
          value: /workspace
      ports:
        - {name: http, containerPort: 8099}
      securityContext:
        readOnlyRootFilesystem: true
        allowPrivilegeEscalation: false
        capabilities:
          drop: [ALL]
          add: [CHOWN, FOWNER, SETUID, SETGID, DAC_OVERRIDE, KILL]
        seccompProfile:
          type: RuntimeDefault
      resources:
        requests: {cpu: "500m", memory: 512Mi}
        limits:   {cpu: "2",    memory: 2Gi}
      volumeMounts:
        - {name: workspace, mountPath: /workspace}
        - {name: tmp, mountPath: /tmp}
  volumes:
    - name: workspace
      persistentVolumeClaim: {claimName: runbox-workspace-v04}
    - name: tmp
      emptyDir: {medium: Memory, sizeLimit: 1Gi}
```

- Set `pidsLimit` through the container runtime; Kubernetes does not expose it
  directly on the Pod spec.
- The image runs tini as PID 1, so no extra init container is needed for
  reaping. Keep `KILL` in the capability set so timeouts can terminate
  commands running as another UID.
- The workspace PVC must be `ReadWriteOnce`; a runner is a single writer.
- Give each Worker a separate volume. The Controller records which Worker owns each identity. Do not load-balance data requests across arbitrary Workers.

## Egress and disk limits

Container-level CPU, memory, PID, and `--network=none` limits are configured per business space (`runbox token create <space> --cpus ... --memory ... --network-none`) or per ephemeral request (`X-Runbox-Isolation: ephemeral`).

Keep `/workspace` (or `/var/lib/runbox`) on a dedicated volume. Monitor both bytes and inodes. `RUNBOX_MIN_FREE_BYTES` and `RUNBOX_MIN_FREE_INODES` pause new allocations when space is low.

## Sizing

Measure peak usage with realistic conversions and builds. Include caches and outputs in volume sizing. Parallelism belongs to callers by default. Set positive concurrency limits and an optional queue through the gateway when needed.

## Monitoring

- `/health` for liveness (no auth).
- `/ready` for readiness: it checks the data directories and state-dir
  writability (no auth). Use this for orchestrator probes.
- `/metrics` for Prometheus text metrics (auth required; configure the scraper
  with `Authorization: Bearer <RUNBOX_TOKEN>`).
- `/v1/capabilities` for limits and detected tools (auth required).
- Logs are JSON when `RUNBOX_LOG_FORMAT=json`; each request line includes
  `request_id`, method, path, status, bytes and duration.
- Watch free space, inodes, memory pressure, restarts, gateway waits, rejected requests and request latency.

## Upgrades

Follow [migration.md](migration.md) when moving from an earlier release. For a compatible update, drain the instance, stop it, retain its volume and matching state database, and wait for readiness after restarting. Keep the configured UID range large enough for existing assignments. Jobs, terminals and sessions live in memory. Export required outputs first.

### Directory permissions

Runbox creates `workspaces/` as `0711`, each per-identity workspace directory (`workspaces/<hash>`) as `0700`, and `state/` as `0700` on startup, re-applying them on restart. Do not tighten the parent `workspaces/` directory to `0700`: in `shared` multi-tenant containers the sandbox UID needs the traverse bit (`+x`) on `workspaces/` to reach its own `0700` directory without being able to list sibling hashes.

## Backup

Preserve the entire volume including `.runbox-volume`, `state/` and workspace ownership. Stop writes before taking a consistent snapshot. SQLite uses WAL, so copying only the database file while running can omit changes. Back up PostgreSQL consistently with the volume when configured. Protect signing material, configuration and backups as secrets. Restore a Worker only after fencing its previous process.

## Troubleshooting

| Symptom | Likely cause |
|---|---|
| `401 unauthorized` | Verify token type, expiry, revocation and the target listener. |
| `400 bad_request` | Check for one identity, at most one valid namespace and a workspace-relative path. See the [API](api.md). |
| `409 busy` | Check gateway budgets and queue size. Deletion also requires an idle workspace. |
| `409 missing_capability` | Check the selected nodes and available kernel features before applying the policy. |
| `413 too_large` | Request/upload over limit; raise `RUNBOX_MAX_REQUEST_BYTES`/`RUNBOX_MAX_UPLOAD_BYTES` and the proxy body size. |
| Timeout despite a large `timeout_seconds` | Value is clamped to `RUNBOX_MAX_TIMEOUT`; the proxy read timeout may also be too low. |
| `409 timeout` but the command keeps running | `CAP_KILL` is missing from the container; add `cap_add: [KILL]`. |
| Zombie/defunct processes accumulate | PID 1 is not reaping; the provided images run tini. If you override the entrypoint, add `--init` or another reaper. |
| No files returned | Write under `out/`, make them non-zero, and create them during the call. Symlinks are skipped. |
| `python: command not found` | Try `python3` and check `/v1/capabilities`. |
| `operation not permitted` when setting UID | Rootless Docker/Podman may not map the UID pool. Run a rootful runtime, choose a mapped range, or use gVisor/one container per tenant. |
| Startup exits with `missing required Linux capabilities` | Add `CHOWN`, `FOWNER`, `SETUID`, `SETGID`, `DAC_OVERRIDE` and `KILL`; only for local development set `RUNBOX_ALLOW_MISSING_CAPS=1`. |
| `/ready` returns 503 | The data root or state directory is missing or not writable. Check the `/workspace` volume and its permissions. |
| `/metrics` returns 401 | Send `Authorization: Bearer <RUNBOX_TOKEN>`; the endpoint is authenticated. |
| Permission errors in commands | On non-Linux or non-root Linux, UID isolation is disabled and files are owned by the current user. In the container the runner must be root. |
| LibreOffice conversion fails under gVisor | Some syscalls are emulated slowly or missing; test your workload or keep LibreOffice outside the sandbox. |
