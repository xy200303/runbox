# Runbox v0.5.0 architecture

Runbox separates host management from in-container execution through three pure-Go (`CGO_ENABLED=0`) components:

- `runbox` (`cmd/runbox`): the `.deb`/`apt` and `.rpm`/`yum` package and host operations CLI (`status`, `doctor`, `pull`, `join`, `relocate`, `token`, `version`).
- `runboxd` (`cmd/runboxd`): the host `systemd` daemon listening on a single business port (`:8099`) and optional management port (`127.0.0.1:8100`). It serves fast file transfers directly on host disk and orchestrates a local 3-tier Docker container pool over bind-mounted Unix Domain Sockets (`exec.sock`).
- `runbox-exec` (`cmd/runbox-exec`): the stateless executor inside sandbox containers. It embeds no SQLite, GORM or Admin UI, and listens exclusively on `/run/runbox-sock/exec.sock` (`0700 root:root` parent directory, `0600` socket).

## Request paths and dual-channel split

```text
Application backend (Go, Python or Node SDK)
   ├── 1. POST /v1/routes/resolve ──────────► Primary / Controller (SQLite or Postgres+Redis)
   └── 2. Direct HTTPS / WS / MCP (:8099) ──► Assigned Host runboxd (zero proxy through Primary)
                                                 ├── Fast File Channel (/v1/transfers, /v1/path,
                                                 │   /v1/files/batch, /v1/archive, DELETE /v1/workspace)
                                                 │     └──► Host NVMe disk under tenant UID (os.OpenRoot)
                                                 └── Execution Channel (/v1/exec*, /v1/sessions*,
                                                     /v1/jobs*, /v1/text, /v1/patch, /v1/list,
                                                     /v1/terminal, /mcp)
                                                       └──► Local AF_UNIX exec.sock (FlushInterval -1)
                                                              ├── shared    (warm multi-tenant, 0700 dirs)
                                                              ├── dedicated (per-identity, idle reap + Wake-on-Traffic)
                                                              └── ephemeral (one-shot, --network=none, optional runsc + warm pool)

Browser (Presign upload / download) ────────► Assigned Host runboxd :8099 (/v1/path?signature=...)
```

1. The application supplies a business token, an identity and optionally a namespace (plus an optional `isolation` tier or `stateless` flag). Standalone clients connect directly to local `runboxd :8099`; cluster clients call `POST /v1/routes/resolve` on the Primary or Controller and cache the assigned host's single `:8099` endpoint and short-lived Ed25519 JWT (`one_shot` stateless routes bypass caching).
2. No dynamic host TCP port range is exposed. Every host uses `:8099` for all workspaces, eliminating Docker `iptables`/`docker-proxy` overhead and allowing `--network=none` containers to communicate over their private bind-mounted `exec.sock`.
3. **Host Fast File Channel**: uploads, downloads, tar archives and browser `Presign` links execute directly on host disk (`/var/lib/runbox/workspaces/<hash>`) under the workspace's assigned Linux UID via `internal/fileops` (`os.OpenRoot`). File transfers never wake a sleeping `dedicated` container and remain downloadable after an `ephemeral` container self-destructs.
4. **Container Execution Channel**: commands, NDJSON streams, sessions, background jobs, text/patch edits, directory listings, WebSocket PTYs and `/mcp` stream with zero buffering over `/run/runbox/pods/<cid>/exec.sock` into `runbox-exec`. If a `dedicated` container was reaped after `idle_ttl`, `runboxd` holds the incoming request, restarts the container and connects `exec.sock` transparently (Wake-on-Traffic).
5. **Zero-dependency Primary & P2P live migration**: `--role=primary` runs the cluster control plane on built-in SQLite + memory cache and embeds an in-process `LocalNode` (`schedulable=true` by default). Switching to PostgreSQL + Redis allows multiple stateless Primary instances (`SealedSeed` persists the Ed25519 cluster seed encrypted in DB). `POST /admin/v1/nodes/:id/migrate` drains active containers on the source host, streams compressed workspace tars directly to the destination host, and switches the `Assignment` row atomically.

## Source map

| Directory | Owns |
| --- | --- |
| `cmd/runboxd` | Host daemon startup, role selection (`standalone`, `primary`, `controller`, `worker`) and local admin CLI |
| `cmd/runbox` | Host operations CLI (`status`, `doctor`, `pull`, `join`, `relocate`, `token`, `version`) |
| `cmd/runbox-exec` | Stateless UDS container executor (`--tenant-mode=multi\|single`, `--one-shot`, gVisor auto-adaptation) |
| `internal/pool`, `execauth` | Docker Engine socket client, auto image pull, 3-tier pool + warm standby pool, UDS zero-buffer proxy and container JWTs |
| `internal/server` | HTTP routing, dual-channel host gateway, WebSocket and MCP adapters, management responses and OpenAPI |
| `internal/auth`, `identity`, `audit` | Token grants, workspace identities, delegated UIDs, route hints and audit events |
| `internal/runner`, `executor`, `session` | Execution, stateless runner mode, gVisor detection, streaming, jobs, interpreters and terminal lifetimes |
| `internal/workspace`, `fileops` | `0700` workspace layout, single-tenant root binding, `os.OpenRoot` file operations and archives |
| `internal/resource`, `settings` | Admission, resource accounting, container tier policy inheritance (`isolation_mode`, `container_runtime`, `idle_ttl_seconds`) |
| `internal/node`, `scheduler` | Registration, embedded Primary `LocalNode`, route signing, leases, P2P live workspace migration and volume recovery |
| `internal/store`, `infrastructure` | GORM persistence (SQLite & PostgreSQL), volume binding and memory/Redis cache access |
| `admin` | React Admin UI built with Vite and embedded with Go |
| `sdk` | Go, Python and Node clients for execution, per-call isolation tiers and administration |
| `deploy` | Image definitions, `.deb`/`.rpm` pure-Go packager (`deploy/packaging/pkgbuild`), `deploy/install.sh` and optional BPF program |
| `website` | Bilingual documentation, static search and published measurements |

## Operational boundaries

Standalone and `primary` default to SQLite and an in-memory cache; PostgreSQL and Redis can be selected independently for multi-primary high availability. Keep the database, volume marker, signing material and ownership metadata consistent across restarts. Live terminals, background jobs and interpreter state end when a container or daemon exits.

Global, namespace and identity policies determine the effective resource limits and default container tier (`shared`, `dedicated` or `ephemeral`). Per-identity cgroup v2 and eBPF network controls apply inside `runc` containers with delegated cgroups and are automatically skipped inside gVisor (`runsc`), where `--network=none` and the user-space Sentry kernel enforce isolation. See [resource policy](resource-policies-v0.4.0.zh-CN.md), [security](security.md), [deployment](deployment.md) and [validation evidence](benchmarks/README.md).
