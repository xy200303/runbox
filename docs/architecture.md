# Runbox architecture

Runbox separates host management from in-container execution through three pure-Go (`CGO_ENABLED=0`) binaries backed by strict AST-verified package boundaries (`internal/arch_test.go`):

- `runbox` (`cmd/runbox` -> `internal/cli`): the Charm TUI setup wizard and 3-OS host operations CLI (`setup`, `upgrade`, `start`, `stop`, `restart`, `status`, `doctor`, `pull`, `token`, `cluster`, `join`, `relocate`).
- `runboxd` (`cmd/runboxd` -> `internal/daemon`): the host daemon (`systemd` on Linux, `launchd` on macOS, Windows Service on Windows) listening on a single port (`:8099`) for `/v1/*`, `/mcp`, and `/admin/`. It serves bare-disk fast file transfers directly on the host and dispatches execution traffic to zero-port sandbox containers over `exec.sock` (Linux bind-mount UDS) or Docker hijacked `vsock` streams (`--dial` on macOS and Windows).
- `runbox-exec` (`cmd/runbox-exec` -> `internal/executor`): the stateless executor inside sandbox containers. It embeds zero SQLite, GORM, Docker, or Admin UI dependencies, publishes zero TCP ports, and trusts identity/UID headers received over its root-owned `0700` `exec.sock`.

## Request paths and business space isolation

```text
Application backend (Go, Python, or Node SDK)
  Authorization: Bearer <Master RUNBOX_TOKEN or rb_<space>_...>
  X-Runbox-Identity: <user_id>
      │
      ├── [Optional Cluster] POST /v1/routes/resolve ──► Server (SQLite or Postgres + Redis)
      └── Direct HTTP / WS / MCP (:8099) ──────────────► Assigned Host runboxd
            ├── Fast File Channel (/v1/transfers, /v1/path, /v1/files/batch,
            │   /v1/archive, DELETE /v1/workspace)
            │     └──► Host bare disk (os.OpenRoot under assigned UID + Space WorkspaceDir)
            ├── Admin Plane (/admin/, /admin/v1/* — Master RUNBOX_TOKEN only)
            └── Execution Channel (/v1/exec*, /v1/sessions*, /v1/jobs*,
                /v1/text, /v1/patch, /v1/list, /v1/terminal, /mcp)
                  └──► Local exec.sock / hijacked vsock (FlushInterval -1)
                         ├── shared    (warm default or isolated per-space container)
                         ├── dedicated (per-identity container, idle reap + Wake-on-Traffic)
                         └── ephemeral (one-shot, --network=none, optional runsc + warm pool)
```

1. **Single-port `:8099` & zero-token sprawl**: one Master `RUNBOX_TOKEN` authenticates both `/admin/` and default-space `/v1/*` + `/mcp`. Creating a space token (`runbox token create bi --dir /data/bi --isolated`) issues an `rb_bi_...` token bound directly to its own `SpaceSpec` (host `WorkspaceDir`, container isolation, image variant, CPU/memory/PID quotas, network policy, and idle TTL). SDK callers never need extra `Group` or `Namespace` headers.
2. **Zero-port container execution**: `runbox-exec` listens exclusively on `/run/runbox-sock/exec.sock`. Because `exec.sock` is owned by `root` (`0700` parent directory, `0600` socket), `runboxd` passes `X-Runbox-Exec-{Subject,Namespace,UID,Permissions}` directly without redundant local JWT signing.
3. **Domain + MVC + Contract boundaries**: `internal/daemon/module/{auth,policy,pool,transfer,cluster}` isolates each domain into `contract`, `dto`, `model` (GORM only), `service` (pure business logic), `controller` (Gin only), and `worker`. Cross-domain dependencies inside `daemon/module/` go exclusively through `<domain>/contract`.

## Source map

| Path | Responsibility |
| --- | --- |
| `cmd/{runboxd,runbox,runbox-exec}` | Thin `main` entrypoints for the host daemon, operations CLI, and container executor |
| `internal/daemon/{bootstrap,router,middleware,infrastructure}` | Daemon lifecycle, unified `:8099` router, OpenAPI 3.1, auth middleware, SQLite/Postgres & memory/Redis |
| `internal/daemon/module/auth` | Master & space `RUNBOX_TOKEN` lifecycle, Admin cookie/CSRF sessions, and identity UID registry |
| `internal/daemon/module/policy` | Runtime admission settings, resource policy inheritance, workload monitoring, and audit trail |
| `internal/daemon/module/pool` | 3-tier Docker container pool, auto image pull, warm standby pool, and UDS/`vsock` reverse proxy |
| `internal/daemon/module/transfer` | Host bare-disk workspaces, presigned browser URLs, P2P tar migration streams, and idle sweeper |
| `internal/daemon/module/cluster` | Zero-dependency SQLite / Postgres cluster control plane, embedded `LocalNode`, Worker leases, and live migration |
| `internal/executor/{bootstrap,router,controller,service,proc}` | Stateless container executor, process/PTY/interpreter runner, and MCP tools |
| `internal/cli` & `internal/cli/platform/{linux,darwin,windows}` | Charm TUI setup wizard, in-place upgrader, mirror auto-detection, and OS service controllers |
| `internal/shared/{config,protocol,caller,admission,docker,workspace,httpx}` | Stateless cross-binary packages (`0700` `os.OpenRoot` file pool, Docker client, config, admission) |
| `admin`, `sdk/{go,python,node}`, `website` | Embedded React Admin UI, Go/Python/Node SDKs, and bilingual documentation site |
| `deploy/{docker,linux,darwin,windows}`, `scripts/pkgbuild` | `install.sh` / `install.ps1`, 3-tier Dockerfiles, OS service units, and pure-Go 3-OS package builder |
