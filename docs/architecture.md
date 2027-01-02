# Runbox architecture

A backend chooses a workspace and sends a command or file request. The host
manages access, storage and containers. A process inside the sandbox runs the
command. The same SDK can address a single host or an HTTPS cluster.

## Follow a request

```mermaid
flowchart TB
    App["Application backend"] --> SDK["Client"]
    SDK -->|Resolve placement in a cluster| Server["Server"]
    Server -->|Worker URL and temporary grant| SDK
    SDK -->|Commands and file streams| Host["Assigned runboxd"]
    Admin["Admin UI or AdminClient"] -->|Settings, grants and placement| Server
    Host --> Auth["Authenticate and select workspace"]
    Auth --> Files["Host file transfer"]
    Files --> Disk["Workspace storage"]
    Auth --> Pool["Container pool"]
    Pool -->|Private execution stream| Exec["runbox-exec"]
    Exec -->|Workspace UID| Process["Command or terminal"]
    Process --> Disk
```

1. **Select a workspace.** A token authorizes requests. Group, optional namespace
   and identity select the workspace. Two authorized credentials addressing the
   same tuple reach the same directory. Rotating a token leaves the directory in place.
2. **Find the host.** With a token and an HTTPS origin, the SDK checks
   `/v1/capabilities`. When routing is available, `POST /v1/routes/resolve`
   returns the assigned Worker and a short-lived grant. File bytes and command
   output travel directly between the SDK and that Worker. Explicit proxy mode
   is available for backends that can only reach the Server.
3. **Handle the operation.** The host can stream files by relative path.
   Commands and interactive sessions go through the container pool to the
   executor. On Linux the host connects to a private Unix socket. Docker Engine
   can carry the connection on Windows and macOS. The executor needs no
   published TCP port.
4. **Return the result.** The caller receives exit status, output or a file
   stream. For browser transfers, issue a signed URL scoped to one operation
   and path. Service tokens and Worker grants stay on the backend.

For local development the Server can handle both placement and execution.
[Security model](security.md) · [HTTP endpoints](api.md) · [Workspace mounts](shared-directories.md)

## Source map

| If you are changing… | Start here | What lives there |
| --- | --- | --- |
| Host commands | [cmd/runbox](../cmd/runbox/) → [internal/cli](../internal/cli/) | Setup, upgrades, platform services and diagnostics |
| Request handling | [cmd/runboxd](../cmd/runboxd/) → [internal/daemon](../internal/daemon/) | Bootstrap, router, middleware, database and cache adapters |
| Sandbox execution | [cmd/runbox-exec](../cmd/runbox-exec/) → [internal/executor](../internal/executor/) | Processes, terminals, execution sessions and command I/O |
| Shared infrastructure | [internal/shared](../internal/shared/) | Configuration, resource admission, Docker client, workspace file operations and HTTP helpers |
| Admin | [admin/src](../admin/README.md) | Application shell, features, React components and client requests |
| SDK behavior | [sdk](../sdk/README.md) and [routing fixtures](../sdk/testdata/routes.json) | Standalone Go, Python and Node.js clients |
| Distribution | [deploy](../deploy/) and [scripts/pkgbuild](../scripts/pkgbuild/) | Dockerfiles, installation scripts, service definitions and host packages |
| End-to-end behavior | [tests/integration](../tests/integration/) and [examples](../examples/README.md) | Linux, SDK, cluster and browser checks |
| Documentation | [docs](README.md) and [website](../website/README.md) | Engineering references, measurements and bilingual site |

## Daemon modules

The [module directory](../internal/daemon/module/) groups code by the owner
of a decision. Use each module's `contract` package when crossing a boundary.
Within a module, controllers handle transport, services apply rules and models
own persistence. Include only the layers a module needs.

| Module | Responsibility |
| --- | --- |
| [auth](../internal/daemon/module/auth/) | Group access, token lifecycle, Admin sessions and identity allocation |
| [assets](../internal/daemon/module/assets/) | Shared directories, read-only mounts and publication to Workers |
| [policy](../internal/daemon/module/policy/) | Runtime settings, admission policy, monitoring and audit |
| [pool](../internal/daemon/module/pool/) | Shared, dedicated and ephemeral containers and executor connections |
| [transfer](../internal/daemon/module/transfer/service/) | Workspace preparation, signed transfers, Admin file operations, migration streams and cleanup |
| [cluster](../internal/daemon/module/cluster/service/) | Placement, membership, monitoring and migration coordination |

### Trace a change across modules

- **A file download** starts in the [router](../internal/daemon/router/).
  Check [workspace resolution](../internal/daemon/module/transfer/service/workspaces.go)
  and [file operations](../internal/shared/workspace/fileops/). Browser links also
  use [signed transfer validation](../internal/daemon/module/transfer/service/signed.go).
- **Moving a workspace** involves [cluster coordination](../internal/daemon/module/cluster/service/migration.go),
  [Worker probes](../internal/daemon/module/cluster/service/worker_probes.go) and
  [transfer streams](../internal/daemon/module/transfer/service/migration.go).
  Exercise recovery with `make test-cluster`.
- **Starting a container** uses the pool and shared Docker adapter. Look in
  [pull.go](../internal/shared/docker/pull.go) for images,
  [containers.go](../internal/shared/docker/containers.go) for lifecycle operations
  and [socket.go](../internal/shared/docker/socket.go) for the execution channel.

Run `go test ./internal -run TestArchitectureBoundaries` after changing imports
or packages. The [architecture tests](../internal/arch_test.go) guard the Go
dependency boundaries. The [contribution guide](../CONTRIBUTING.md) lists
the additional checks for each change.
