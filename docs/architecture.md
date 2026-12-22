# Runbox v0.4.0 architecture

The Linux service ships as `runboxd` with an optional embedded management console. Standalone deployments keep the workspace and control state on one host. A cluster separates placement and management from the execution path. See the [design and acceptance criteria](design-v0.4.0.zh-CN.md) and [previous architecture](https://github.com/xy200303/runbox/blob/v0.3.0/docs/architecture.md).

## Request paths

```text
Application backend using the Go, Python or Node SDK
   ├── resolve identity ───────────► Controller ───► persisted assignment
   └── HTTPS, WebSocket or MCP ───► Worker ───────► local volume
                                       │
                                       └──► processes under the identity UID

Operator or management SDK ──► separate management listener
```

1. The application supplies a business token, an identity and optionally a namespace. A standalone SDK sends these to its local service. In a cluster the SDK resolves a route with the Controller.
2. The first placement selects a ready Worker with the required capabilities. The SDK caches a short-lived access token and the Worker's advertised HTTPS endpoint. Commands, files, terminals, logs and MCP sessions connect directly. Each SDK client has its own cache. An ambiguous connection failure never triggers automatic replay of a write or command.
3. The runner checks authorization and the effective gateway policy. Directory addressing uses lowercase SHA-256 over the exact identity bytes or `namespace + NUL + identity`. Only stateful operations such as UID assignment need the registry. A token rotation keeps the same address.
4. Commands and file helpers use the assigned UID and GID. Relative paths start at the workspace root. The caller orders conflicting operations. The gateway accepts parallel operations for the same identity by default. Deletion and reclamation wait for an idle workspace.
5. Worker heartbeats deliver policy updates, leases and revocations. The Controller tracks acknowledgements. The [recovery procedure](cluster-v0.4.0.zh-CN.md) requires fencing the original writer before reattaching a volume.

## Source map

| Directory | Owns |
| --- | --- |
| `cmd/runboxd` | Startup, process lifecycle, local administration and role selection |
| `internal/server` | HTTP routing, WebSocket and MCP adapters, management responses and OpenAPI |
| `internal/auth`, `identity`, `audit` | Token grants, workspace identities, UID assignments and audit events |
| `internal/runner`, `executor`, `session` | Execution, streaming, jobs, interpreters and terminal lifetimes |
| `internal/workspace`, `fileops` | Local workspace layout, artifacts, file operations and archives |
| `internal/resource`, `settings` | Admission, resource accounting, policy inheritance and configuration changes |
| `internal/node`, `scheduler` | Registration, placement, route signing, leases and relocation |
| `internal/store`, `infrastructure` | GORM persistence, volume binding and cache access |
| `console` | React management console built with Vite and embedded with Go |
| `sdk` | Go, Python and Node clients for execution and administration |
| `deploy` | Image definitions, package installers, optional network program and Compose overrides |
| `website` | Bilingual documentation, static search and published measurements |

## Operational boundaries

Standalone defaults to SQLite and an in-memory cache. The storage and cache drivers can be selected independently. Keep the database, volume marker, signing material and ownership metadata consistent across restarts. Each Worker owns a separate volume. Live terminals, background jobs and interpreter state end when the process exits.

Global, namespace and identity policies determine the effective settings. Admission limits default to zero. Per-identity kernel controls require an explicitly delegated cgroup v2 subtree. See [resource policy](resource-policies-v0.4.0.zh-CN.md), [security](security.md), [deployment](deployment.md) and [validation evidence](benchmarks/README.md).
