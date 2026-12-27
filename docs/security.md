# Security model

Runbox runs arbitrary code on purpose. This document states what it protects,
how, and where the boundary ends.

## Threat model

**Untrusted:** the command string and every file the agent uploads or creates.
It may try to read other users' files, escape the workspace, exhaust resources,
steal a token or attack the host.

**Trusted:** the runner binary, its configuration, the image and the host.

**Application boundary**. A business token grants operations within its scope. The upstream application authenticates end users and supplies `X-Runbox-Identity` and optionally `X-Runbox-Namespace`. Anyone with the token can act within that grant. Never forward identity headers from an untrusted client.

**Credentials**. Keep business, administration, cluster join and node credentials separate. Controller-issued short-lived access tokens bind the Worker and workspace. After revocation, check Worker acknowledgements and outstanding expiry in the Admin UI. Keep the management listener and local recovery socket private.

## Trust boundaries

```
untrusted command ── UID + 0700 workspace permissions ──► other identities' files (shared tier)
                  ── dedicated per-identity container ──► separate PID, /tmp & single-workspace mount
                  ── ephemeral (--network=none + runsc) ──► user-space kernel & network cutoff
```

On a Linux host deployment, `runboxd` runs on the host (`:8099`), performs bare-disk file and presigned transfers directly under the assigned UID (`os.OpenRoot`), and forwards command execution over a `0700` root-owned Unix Domain Socket (`exec.sock`) into stateless `runbox-exec` sandbox containers (`shared`, `dedicated`, or `ephemeral`).

## Controls

| Control | Implementation | Why |
|---|---|---|
| Per-identity workspace | `<root>/workspaces/<key>` | Prevents one caller from listing another's files by default. |
| Per-identity UID | Stable UID from `[UID_MIN, UID_MAX)`, `syscall.Credential` | A command cannot `chmod` or overwrite another identity's files even if it guesses paths. Supplementary groups are cleared. |
| Persistent UID mapping | GORM records and the bound volume | A worker must retain the correct ownership after restart. |
| Identity addressing | Hash of namespace and identity | Token changes keep the same directory. Knowing a hash gives no grant. |
| File operations | Linux helper under the workspace UID and GID | Upload, edit and download honor directory permissions and ACLs. |
| Directory modes | workspace `0700`, home dirs `0700`, files `0640`, socket dir `0700` (`root:root`) | Other UIDs in a `shared` container cannot traverse sibling workspaces or access host `exec.sock` sockets. |
| Root directories | `workspaces/` is `0711`, `state/` is `0700`, `runbox.db*` is `0600` | An identity can reach its own workspace by path but cannot list the other identities or read the identity table. |
| UID recycling | `DELETE /v1/workspace` and retention expiry delete the identity row | The pool is not a lifetime quota on tenants. |
| Reap before reuse | `killUIDProcesses` runs before a UID returns to the pool | A recycled UID cannot inherit daemons the previous identity left behind. |

| Minimal environment | Explicit child environment | The service's token and database settings stay out of sandbox commands. |
| Process-group kill | `Setpgid` + `kill(-pid, SIGKILL)` | A timeout kills the shell and its children, not other identities' processes. |
| Kill capability | `CAP_KILL` in the container | A root runner cannot signal a command running as UID 20000 without it. Without `CAP_KILL`, a timeout returns but leaves the command alive. |
| Child reaping | tini as PID 1 | Killed command trees are reparented to PID 1; an app that does not reap accumulates zombies. |
| Bounded output | Head+tail buffer per stream | A `yes` loop cannot exhaust RAM. |
| Output caps | Count and total bytes | Bounds response size and disk reads. |
| Path validation | Workspace-relative paths and descriptor-based traversal | Rejects absolute paths, parent traversal and link jumps. |
| Identity validation | Case-sensitive identity and optional namespace | Rejects duplicates and malformed headers before selection. |
| Upload size enforcement | Limit reader, not `Content-Length` | A lying header cannot fill the disk. |
| Request body cap | `http.MaxBytesReader` | Bounds multipart parsing memory/disk. |
| Graceful shutdown | `http.Server.Shutdown` | In-flight commands finish or are cut by timeout. |
| Health without auth | `/health` and `/ready` only | Probes work; no data is exposed. `/ready` checks storage writability. |
| Metrics authentication | `/metrics` requires `Authorization: Bearer` | Counters are operational data, not public. Labels are bounded. |

Keep `workspaces/` traversable by the assigned UIDs. The parent directory uses `0711` to permit traversal while preventing directory listing.

## Container hardening

The provided compose file:

- runs the root filesystem read-only;
- mounts an executable tmpfs at `/tmp` (LibreOffice and package managers need
  it) and nothing else executable;
- drops all capabilities, adding back only `CHOWN`, `FOWNER`, `SETUID`,
  `SETGID` and `DAC_OVERRIDE` for workspace ownership, plus `KILL` so a timeout
  can signal a command running as the identity's UID;
- runs a tiny init (tini) as PID 1 so killed command trees are reaped instead
  of accumulating as zombies;
- fails closed at startup when the process is root and a required capability is
  missing; `RUNBOX_ALLOW_MISSING_CAPS=1` exists only for local development;
- sets `no-new-privileges`;
- limits memory, CPU and pids;
- mounts only the workspace volume;
- declares a health check and `restart: unless-stopped`.

The container intentionally runs as root **inside its own namespace**. Without
that it cannot assign UIDs. Retain the runtime capability restrictions and seccomp profile.

## What Runbox does not protect against

### Shared kernel

Containers share the host kernel. A kernel or runtime vulnerability can turn a
container escape into host compromise. Keep the host and runtime patched. For
hostile tenants, use gVisor or a microVM.

### Cross-identity process visibility (`shared` tier)

In the default `shared` container tier, active identities share the container's PID namespace and can see sibling PIDs through `/proc` (though they cannot signal them). Switch an identity or namespace policy to `dedicated` or `ephemeral` to isolate each identity in its own container PID namespace and bind-mount only its own workspace directory.

### Shared `/tmp` (`shared` tier)

`TMPDIR`/`TEMP`/`TMP` point inside the workspace, but tools that hardcode `/tmp` share the container tmpfs in `shared` mode (`0600` files remain unreadable by other UIDs, while filenames are visible). Selecting `dedicated` or `ephemeral` gives the workload a private `/tmp` tmpfs.

### Resource fairness and disk

Default Compose limits the entire container. Optional per-identity CPU, memory and process controls require a delegated cgroup v2 subtree. The [policy guide](https://github.com/xy200303/runbox/blob/228df19cef3410abaec0b76d6157008eb29610ee/docs/resource-policies-v0.4.0.zh-CN.md) explains capability checks. The gateway allows concurrent operations by default. Set admission limits only where the deployment needs them.

Monitor bytes and inodes. Low-space thresholds pause new allocations. Writes already in progress can still fill the volume. Apply hard limits at the storage layer.

### Network egress

Without an activated network policy, commands share the container's reachability. Restrict access to the control network at deployment. Per-identity filtering and bandwidth controls require the optional network program and a suitable Linux environment. See [deployment](deployment.md#egress-and-disk-limits).

### Concurrent writes and processes

Commands, sessions, jobs and file operations for the same workspace may overlap. Schedule conflicting writes in the calling application. An atomic file replacement cannot resolve competing writers. Background processes may continue modifying workspace contents after a request returns. Keep credentials outside the workspace and use separate isolation domains where required.

### No custom seccomp profile

The image relies on Docker's default seccomp profile. A tighter profile is
possible but not supplied; gVisor is the recommended stronger boundary.

## Deployment checklist

- [ ] Inject distinct `RUNBOX_TOKEN` and admin credentials at deployment. Keep them out of image layers, logs and version control.
- [ ] Bind the port to a private network or put TLS and authentication in front.
- [ ] Keep `read_only`, `cap_drop`, `no-new-privileges`, and the tmpfs mount.
- [ ] Set memory, CPU and pid limits appropriate to your workload.
- [ ] Add a network policy or firewall for egress.
- [ ] Enforce a real disk quota on the workspace volume.
- [ ] Monitor readiness, free bytes, free inodes, memory pressure, task timeouts and gateway rejections.
- [ ] Patch the host, Docker and the image regularly.
- [ ] Do not bake application secrets into the image; commands can read any
      world-readable file in it.

## Why not one container per user

A container per user gives a stronger boundary, but on a single machine it
duplicates the runtime and needs a scheduler or a pool. Runbox chooses one
container with per-identity UIDs and workspaces, plus the file-isolation layer
described above. That is the right default for semi-trusted users and internal
agents; it is not a claim that a shared kernel is a microVM boundary. The
sections below are the upgrade path when the trust level changes.

## Stronger isolation

### gVisor (smallest change)

Install `runsc` on the host, then:

```bash
docker run --runtime=runsc ... runbox:latest
```

or in compose:

```yaml
services:
  runbox:
    runtime: runsc
```

The application and its filesystem layout do not change. Syscall-heavy
workloads (some Python/NumPy paths) may be slower; measure before switching.

### microVM

E2B, microsandbox and similar projects run each sandbox in a microVM
(Firecracker/libkrun). Runbox's HTTP contract could be implemented behind such
a runtime, but this repository does not do so. Use them when tenants are
mutually hostile or the host runs untrusted code from the internet.

### One container per tenant

For a small number of strong tenants, give each its own Runbox container and
volume. Isolation becomes the container boundary, and a noisy tenant cannot
see or starve another. The cost is operational: one service and volume each.

## CVEs and patching

Container security is four layers. Patching one layer does not fix the others.

| Layer | Who owns it | How it gets fixed |
|---|---|---|
| Host kernel | The machine operator | Kernel updates, reboot/livepatch, hypervisor patching. Containers share the kernel; an image update cannot fix a kernel CVE. |
| Container runtime | The machine operator | Update Docker/containerd/runc, or the Kubernetes node runtime. Runtime escapes are usually host-side bugs. |
| Image packages | Runbox image maintainers | Rebuild from the current `debian:bookworm-slim` and Debian security updates; do not run a months-old image. |
| Go/npm/Python dependencies | Upstream projects | `govulncheck`, `npm audit`, Dependabot, and regular upgrades. |

`debian:bookworm-slim` is a moving tag: a rebuild picks up Debian point releases
and security fixes. The CI build uses the current base; production should rebuild
on a schedule (for example weekly) and after Debian security advisories, not only
when application code changes.

Use the following checks when reviewing image updates.

1. Start [the security workflow](../.github/workflows/security.yml) manually from Actions to run
   `govulncheck`, `npm audit` and a Trivy image scan for critical fixable issues.
2. Dependabot proposes Go, npm, Python and GitHub Actions updates.
3. Image scans report the package and CVE; triage `ignore-unfixed` findings
   separately. Rebuild after the base or a dependency is fixed.
4. `docker.yml` publishes provenance and SBOM attestations with tagged images.
5. The host operator patches the kernel and container runtime; for hostile
   tenants, run under gVisor or a microVM, which also narrows the host kernel
   surface.

The `full` image includes LibreOffice, a large parser with a correspondingly
large CVE surface. For untrusted documents, prefer the `minimal` image plus a
dedicated converter service, or run the full image under gVisor. Keep the
read-only root, dropped capabilities, `no-new-privileges`, seccomp defaults and
egress policy in place; they reduce the impact of a userspace CVE but do not
replace patching.

## Reporting

See [SECURITY.md](../SECURITY.md). Do not open a public issue for a
vulnerability.
