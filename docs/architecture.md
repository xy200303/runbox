# Architecture

## Goals

- Give an agent a Linux workspace it can edit freely, across multiple calls.
- Be the sandbox you run on one server: no cluster or scheduler required.
- Keep execution isolated enough for mutually non-hostile users on one host.
- Keep the deployable unit small: one binary, one container, embedded SQLite.
- Keep the wire contract usable from any language.

## Non-goals

- Strong isolation between hostile tenants. That requires a stronger boundary
  (gVisor, microVM) or one container per tenant.
- Distributed scheduling. One runner owns its local workspaces.
- Shared storage or identity routing across replicas. A load balancer needs
  sticky routing, which is the operator's job rather than a runner feature.
- Filesystem-level disk quotas and per-command egress filtering. Both live at the
  host or platform layer; the runner only enforces a soft pre-execution check.
- Hosting the agent or running the model loop. Runbox executes the commands and
  stores the files the agent asks for; the agent itself runs elsewhere.

## Design rationale: one box, many identities

A container per user is the simplest isolation story, but it duplicates the
runtime on every identity and needs orchestration on a single machine. Runbox
instead keeps one long-lived container and multiplies identities inside it: a
stable UID and a private workspace provide the boundary, and one process serves
many identities.

This is the dify-sandbox shape. Runbox adds a file-isolation layer on top:
per-identity workspace and quota, symlink-safe path resolution and bounded
output. Persistence is the caller's responsibility.

The choice optimizes single-machine deployment and resource use, not
hostile-tenant isolation. The shared kernel is the trade-off; gVisor or one
container per trust domain is the upgrade path, and neither changes the HTTP
contract.

## Components

```
SDKs / HTTP / WebSocket / MCP clients
         |
         v
   internal/server
         |
         v
   internal/runner
         |
         +--- internal/identity ---- internal/store ---- SQLite
         +--- internal/workspace --- filesystem
         +--- internal/executor ---- child processes
```

| Package | Role |
|---|---|
| `cmd/runboxd/` | Creates the service, starts the sweeper and drains requests on shutdown. |
| `internal/config/` | Owns defaults, environment parsing and validation. Only the embedded `config.Runner` settings reach the runner. |
| `internal/server/` | Routes requests, authenticates callers, parses multipart uploads and streams downloads. |
| `internal/runner/` | Coordinates identity locks, execution slots, workspace preparation and cleanup. |
| `internal/identity/` | Validates callers, allocates UIDs and restores assignments across restarts. |
| `internal/store/` | Stores identity records and timestamps in SQLite using GORM. |
| `internal/workspace/` | Manages directories, permissions, path checks, files, archives, quota and output collection. |
| `internal/executor/` | Starts and stops processes, sets credentials and environment, and bounds stdout and stderr. |
| `sdk/go/` | Public wire types, validation and HTTP client. It has no `internal/` imports. |
| `sdk/python/`, `sdk/node/` | Python and Node clients. |
| `website/` | Static product site deployed to GitHub Pages. |

The HTTP server uses a concrete `*runner.Runner`. A compile-time check keeps
the runner compatible with `sandbox.Backend`. The three packages coordinated
by the runner are independent of each other. During workspace deletion the
runner supplies the executor's process cleanup function to the registry so
that a UID can return to the pool only after cleanup succeeds.

## Protocols

HTTP, WebSocket and MCP handlers call the same runner in process. Each
uses the caller identity from authenticated request headers. Stream
foreground command output as NDJSON, use a WebSocket for a Linux PTY,
or use MCP Streamable HTTP for tool calls. Agents run standard commands
such as `rg`, `grep` and `find` through the command executor. See the
[protocol and SDK guide](agent-api.md).

Large transfers use HTTP. A gateway can pass its inbound request body
to an SDK and stream a download to its response writer. The gateway
needs no staging file. At the destination Runbox writes an upload to a
temporary name, sets permissions and renames the complete file. File
handlers use Go's `os.Root` to constrain path operations to a workspace
even while background processes change files.

## Filesystem layout

```
<root>/
├── workspaces/
│   └── <key>/                          0750, owned by the identity UID
│       ├── files/                      uploads
│       ├── out/                        artifacts returned to the caller
│       ├── .tmp/                       TMPDIR, TEMP, TMP
│       ├── .cache/  .config/           XDG directories
│       ├── .local/                     pip --user, XDG data
│       ├── .npm-global/                npm global prefix
│       └── .npm-cache/
└── state/
    ├── runbox.db                     SQLite: identities, UIDs, metadata
    ├── runbox.db-wal                 WAL journal while the runner is active
    └── runbox.db-shm                 shared-memory index while active
```

`<root>` is `/workspace` in the image and `.runbox` by default.

## Identity and UID model

- Identity is exactly one of two forms:
  - **Token**: a single opaque identifier (1-256 visible ASCII characters);
  - **Scoped**: namespace + principal (each 1-128 `[A-Za-z0-9._-]`).
  Supplying both forms, or half of the scoped form, is rejected.
- Both forms normalize to a SHA-256 canonical key. The key, not the raw value,
  is used for directories, UID assignments and locks. Scoped
  namespace/principal are stored in the `identities` table of
  `state/runbox.db` for future tenant-level operations; tokens are never
  persisted.
- On Linux, if the process is root, each identity receives a UID from
  `[RUNBOX_UID_MIN, RUNBOX_UID_MAX)`. The assignment is written to SQLite, so
  the same identity keeps the same UID across restarts and file ownership
  stays valid.
- The pool is finite. If it is exhausted, the request fails with
  `409 uid_exhausted`; UIDs are never derived or reused implicitly, because
  that would conflict with files already owned by another identity.
- Workspace directories and uploads are `chown`ed to that UID. Commands run
  with `syscall.Credential`, clearing supplementary groups.
- If a workspace's `files/` or `out/` directory has a different owner (for
  example after moving data in), the whole tree is `chown`ed before the next
  command. New directories are always created as the runner and handed to the
  identity, so the check stays cheap.
- If the process is not root (local development on Linux) or the platform is
  not Linux (tests), commands run as the current user and UID isolation is
  disabled. The HTTP and file behavior is otherwise identical.

## Concurrency

Foreground commands, patches, text operations, uploads and removals acquire
a per-identity lock. `OpenPath` and `List` can run while a command executes.
Jobs and terminals release the lock after setup and keep the UID assigned
until the process ends. Callers coordinate simultaneous file changes.
The sweeper skips locked or active workspaces. Explicit deletion returns
`409 busy` while the identity has active jobs or terminals.

All commands, jobs, patches and terminals share the
`RUNBOX_MAX_CONCURRENCY` slots. An attempt to acquire a slot while all
are occupied returns `409 busy`. A job keeps running across disconnects.
Each log retains up to 1 MiB in a byte ring, subject to the configured
stdout limit. The registry expires completed jobs after 30 minutes and
evicts old completions under pressure. State lives in memory. Shutdown
cancels running jobs and terminals.

## Synchronous execution lifecycle

1. Validate the caller and command. Multipart attachments stream into the
   workspace before the command runs.
2. Acquire the identity lock and a concurrency slot.
3. Create or repair the workspace and its XDG/home directories.
4. Measure the workspace; refuse when above `RUNBOX_QUOTA_BYTES`.
5. If privileges allow, check the owner of the workspace, `files/` and `out/`;
   a mismatch triggers a one-off recursive chown to the identity's UID.
6. Snapshot recent output metadata, clamp the timeout and start `/bin/sh -c <command>` with:
   - `Dir` = workspace;
   - a minimal environment built from scratch (`HOME`, `PATH`, `TMPDIR`,
     `XDG_*`, pip/npm prefixes, `LANG`);
   - a new process group (`Setpgid`), and the identity's credentials on Linux.
7. Capture stdout and stderr into bounded head+tail buffers.
8. On timeout or client cancellation, kill the process group (`SIGKILL`), wait
   briefly for the pipes to close, and report `409 timeout` / `408 canceled`.
   This requires `CAP_KILL`; without it the error message says the kill failed.
9. Collect regular files under `out/` modified since the call started, honoring
   count and size caps and skipping symlinks.
10. Release the slot and lock, and return `exit_code` and output paths.

Non-zero exits are normal results, not transport errors.

## Path handling

All paths go through `sandbox.NormalizeRel`:

- backslashes become `/`;
- `./` prefixes are removed;
- absolute paths, drive letters, control characters, empty segments and `..`
  are rejected.

`internal/workspace.resolvedPath` resolves symlinks and returns a
workspace-relative name for existing download targets. File operations
use `os.Root` to keep the final lookup within the workspace even if a
process changes a symlink. Downloads check that the opened file is the
same regular file inspected before opening.

## Output collection

- Before execution, record the file identity, modification time and size of
  recent regular files in `out/`. Walk the directory again after execution
  and skip unchanged entries before applying output limits. A rewrite that
  preserves all three metadata values is indistinguishable from an unchanged file.
- Skips directories, symlinks, zero-byte files and files older than
  `startedAt - 1s` (filesystem timestamp granularity).
- Returns workspace-relative paths with `/` separators.
- Stops at `RUNBOX_MAX_OUTPUT_FILES` and skips files that would push the
  total above `RUNBOX_MAX_OUTPUT_BYTES`.

Ordering is deterministic (sorted by name).

## Retention

A background sweep runs every `RUNBOX_SWEEP_INTERVAL`. For each workspace it:

- computes the newest modification time in the tree;
- if older than `RUNBOX_RETENTION` with no identity lock, active job or terminal,
  removes the workspace directory and releases its UID after process cleanup.

The next call recreates the workspace and its conventional directories.

## Failure behavior

| Failure | Behavior |
|---|---|
| Runner restarts | Workspaces and UID mappings survive on disk. Startup fails if a stored UID lies outside the configured range. |
| Command killed by signal | `exit_code` is `-1` on Unix; stdout/stderr are still returned. |
| Output pipe held by a grandchild | After a kill, the runner waits at most 5 seconds, then returns instead of leaking the request goroutine. |
| Disk full | Upload/exec returns an internal error; the workspace remains. |

## Multiple replicas

Workspaces are local. Running several replicas behind a load balancer needs
one of:

- sticky routing by canonical identity key;
- a shared volume with a single writer per identity (not provided);
- accepting that an identity may land on a fresh workspace.

## Testing changes

Package tests live beside their implementations. Run `go test -race ./...`
to exercise them. Build the minimal image with
`docker build -f deploy/Dockerfile.minimal -t runbox:ci .`, then run
`make test-integration` to check UID isolation, persistence, configured
archive limits and graceful shutdown with a real Linux process.
Use `make test-sdk-integration` for the Python and Node end-to-end checks
after installing the [test dependencies](../CONTRIBUTING.md).
