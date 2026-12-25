# Deployment

Upgrades from v0.4.x to v0.5.0 keep the existing database and workspace directory layout. Use a new database and volume when migrating from v0.3 or earlier. Follow the [cutover checklist](migration.md) for an existing installation or the [cluster guide](cluster-v0.4.0.zh-CN.md) for multiple hosts.

## Host system packages (`apt` / `dnf` / `yum`)

Recommended production deployments install the `runbox` Linux package directly on each host with Docker Engine running. The package installs `/usr/bin/runbox` (host CLI), `/usr/bin/runboxd` (host daemon), `/lib/systemd/system/runboxd.service` and `/etc/runbox/runboxd.env` (`0600`).

```bash
# Interactive setup wizard (Global / GitHub)
curl -fL --progress-bar https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh -o install.sh && sudo sh install.sh

# Mainland China mirror (Gitee CDN + Aliyun Docker + Hub mirror fallback)
curl -fL --progress-bar https://gitee.com/xiaoyun2003/runbox/raw/main/deploy/install.sh -o install.sh && sudo sh install.sh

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

Build `.deb` (`amd64`, `arm64`) and `.rpm` (`x86_64`, `aarch64`) packages directly from source on any platform (`CGO_ENABLED=0`) with:

```bash
make package
# Outputs dist/packages/runbox_0.5.1_amd64.deb, runbox-0.5.1-1.x86_64.rpm, and dist/gitee-packages/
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
| `full` (default) | Toolbox plus TeX Live, CJK fonts, Pandoc, LibreOffice and scientific Python | Chinese LaTeX, document conversion and data analysis |
| `minimal` | Debian 12 slim, Git, ripgrep, Python, Node.js and Poppler | Code, text and PDF extraction |
| `toolbox` | Minimal plus native build tools, Git LFS, pytest, TypeScript and formatters | Compilation and testing |

### Build from source

Run one of these commands from the repository root with BuildKit enabled.
Each Dockerfile builds the runner and its toolchain from source in one
invocation. Compose uses `deploy/Dockerfile.full` by default.

```bash
docker build -f deploy/Dockerfile.minimal -t runbox:minimal .
docker build -f deploy/Dockerfile.toolbox -t runbox:toolbox .
docker build -f deploy/Dockerfile.full -t runbox:latest .
```

The corresponding Make targets are `docker-minimal`, `docker-toolbox` and
`docker-full`. `make docker` still builds `full`. Make tags the images with
the version and `latest`, appending `-minimal` or `-toolbox` as appropriate.

All variants use [the common package installer](../deploy/install/minimal.sh).
The two development images also run [the toolbox installer](../deploy/install/toolbox.sh).
BuildKit mounts these files only during installation. The
[full Dockerfile](../deploy/Dockerfile.full) adds office, data and TeX packages.
Each variant copies the runner binary last so a code change can reuse the
package layers.

The [manual release workflow](../CONTRIBUTING.md#releases) publishes these multi-architecture tags.

```text
xy200303/runbox:latest
xy200303/runbox:latest-minimal
xy200303/runbox:v0.5.0
xy200303/runbox:v0.5.0-minimal
xy200303/runbox:v0.5.0-toolbox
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

The runner injects those two values into every command as `PIP_INDEX_URL` and
`NPM_CONFIG_REGISTRY`; environment variables take precedence over the config
files. To change the image default instead, rebuild with
`--build-arg PIP_MIRROR=... / NPM_MIRROR=...`.

### Restricted networks

Use these mirrors for Go and runtime packages. Admin and BPF stages also need their own registries.

```bash
docker build -f deploy/Dockerfile.full \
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

## Docker

```bash
export RUNBOX_TOKEN="$(openssl rand -hex 32)"
docker run -d --name runbox \
  -p 127.0.0.1:8099:8099 \
  -e RUNBOX_TOKEN \
  -v runbox-workspace-v04:/workspace \
  --read-only \
  --tmpfs /tmp:rw,exec,nosuid,size=1g \
  --cap-drop ALL \
  --cap-add CHOWN --cap-add FOWNER --cap-add SETUID --cap-add SETGID --cap-add DAC_OVERRIDE --cap-add KILL \
  --security-opt no-new-privileges:true \
  --memory 2g --cpus 2 --pids-limit 256 \
  --restart unless-stopped \
  runbox:latest
```

The bind address `127.0.0.1` is deliberate: expose the runner through a
gateway, not the public internet.

## Docker Compose

```bash
cp .env.example .env
# set RUNBOX_TOKEN
docker compose up -d --build
docker compose ps
curl -fsS http://127.0.0.1:8099/health
curl -fsS http://127.0.0.1:8099/ready
```

The image runs tini as PID 1 and the compose file grants `KILL`. Keep both:
without `KILL`, a timeout returns but the command keeps running as the
identity's UID; without a reaping init, killed descendants accumulate as
zombies.

The repository's `docker-compose.yml` includes the read-only root, tmpfs,
capability drop, resource limits and health check.

### Management API and embedded Admin

Use `docker compose -f docker-compose.yml -f deploy/compose.admin.yml up -d --build` for a separate admin listener on `127.0.0.1:8100`. Supply a distinct `RUNBOX_ADMIN_TOKEN` at first startup or retrieve the generated value once within ten minutes with `docker exec runbox runboxd admin token show`. Protect this output. Existing installations use persisted token records.

Serve the Admin UI on its own HTTPS origin, preserve Host and Origin, and disable buffering on `/admin/v1/events`. Set `RUNBOX_ADMIN_UI_ENABLED=false` for API-only management. The [Admin guide](admin-v0.4.0.zh-CN.md) covers permissions and rollback. Compose publishes the business port on all host interfaces by default. Limit its exposure to trusted clients.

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

The default deployment uses the container's network policy and CPU, memory and process limits. To enable per-identity resource control, provide a dedicated delegated cgroup v2 subtree. Network policies also require an enabled BPF object. Review the [prerequisites and capability checks](resource-policies-v0.4.0.zh-CN.md) first.

Keep `/workspace` on a dedicated volume. Monitor both bytes and inodes. `RUNBOX_MIN_FREE_BYTES` and `RUNBOX_MIN_FREE_INODES` pause new allocations when space is low. Existing commands may still write. Use storage-level limits for a hard ceiling. Runbox does not count source files on admission.

## Sizing

Compose starts with 2 CPUs, 2 GiB and 256 processes. Measure peak usage with realistic conversions and builds. Include caches and outputs in volume sizing. Parallelism belongs to callers by default. Set positive concurrency limits and an optional queue through the gateway when needed.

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

Preserve the entire volume including `.runbox-volume`, `state/` and workspace ownership. Stop writes before taking a consistent snapshot. SQLite uses WAL, so copying only the database file while running can omit changes. Back up PostgreSQL consistently with the volume when configured. Protect signing material, configuration and backups as secrets. Restore a Worker only after fencing its previous process. Follow the [recovery procedure](cluster-v0.4.0.zh-CN.md).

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
