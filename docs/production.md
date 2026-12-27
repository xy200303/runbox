# Production checklist

Start with the [deployment guide](deployment.md). Before upgrading from an older version, follow the [v0.4.0 cutover plan](migration.md).

## Reference topology

A trusted application authorizes end users. It supplies a scoped business token, `X-Runbox-Identity` and optionally `X-Runbox-Namespace`. The token controls access. The namespace and identity select the workspace across token rotations.

- Standalone clients contact the runner directly. Defaults are SQLite and an in-memory cache. PostgreSQL and Redis can be selected independently.
- Cluster clients contact the Controller for placement. The SDK uses a short-lived credential to reach the assigned Worker directly for commands, interactive sessions, logs and file transfers. Each Worker needs its own persistent volume and a reachable HTTPS endpoint.
- Place the admin listener on a private network with a separate HTTPS origin. Protect admin credentials separately. Use the [Admin](https://github.com/xy200303/runbox/blob/228df19cef3410abaec0b76d6157008eb29610ee/docs/admin-v0.4.0.zh-CN.md) to edit budgets, review effective policy and track Worker acknowledgements.

## Hard prerequisites

- [ ] A rootful container runtime. UID isolation needs `setuid` to the identity
      UID; rootless runtimes may not map the pool.
- [ ] `CAP_KILL`, `CHOWN`, `FOWNER`, `SETUID`, `SETGID`, `DAC_OVERRIDE`. Runbox
      fails closed at startup if any is missing when running as root.
      `RUNBOX_ALLOW_MISSING_CAPS=1` is for development only.
- [ ] Read-only root filesystem, executable tmpfs at `/tmp`, a writable
      `/workspace` volume, and `no-new-privileges`.
- [ ] Memory, CPU and process limits on the container. Verify kernel capabilities before applying [identity policies](https://github.com/xy200303/runbox/blob/228df19cef3410abaec0b76d6157008eb29610ee/docs/resource-policies-v0.4.0.zh-CN.md).
- [ ] Dedicated storage with alerts for free bytes and inodes.
- [ ] An egress policy covering the deployment's control and data networks.
- [ ] TLS and caller authentication at the gateway. The in-process listener is
      plain HTTP by default.

## Capacity starting point

Measure with your real commands; these are starting values, not guarantees.

| Resource | Starting point | Notes |
|---|---|---|
| Container CPU | 2 vCPU | LibreOffice and pandas dominate. |
| Container memory | 2 GiB | One large Python job or one office conversion with headroom. |
| Gateway | Caller-controlled by default | Set a positive node or identity budget to enable admission limits. Track queue waits and rejections. |
| Volume | Size from measured growth | Include dependencies, caches, logs, output files and free inodes. |
| Retention | Set for each deployment | Preview idle workspace cleanup before reducing retention. |
| Pids limit | 256 | Include helpers and background jobs. |
| Image | Choose by workload | See the [tool inventory](toolchain.md). |

## Security operations

- Inject bootstrap tokens at first start. Use scoped business tokens per platform and rotate them through the admin API. Verify revocation receipts in a cluster.
- Protect the fixed Join Token. Rotate it if disclosed. Existing Workers reconnect with their own credentials.
- Terminate TLS and authenticate callers at the gateway. If the gateway sets
  identity headers, strip client-supplied copies.
- Keep the capability set minimal; do not add `SYS_ADMIN`, `NET_ADMIN` or
  `DAC_READ_SEARCH`.
- Patch the host, Docker/containerd and the image. Rebuild monthly at minimum.
- Use gVisor (`--runtime=runsc`) or one container per trust domain when tenants
  are mutually hostile. The shared kernel is the documented boundary.
- Do not bake application secrets into the image; commands can read
  world-readable files.

## Data lifecycle

- Export durable artifacts to application storage. Deleting a workspace removes its files.
- Snapshot the volume, UID assignments, database and signing state together. See [backup](deployment.md#backup).
- Draining and restarting ends in-memory execution state. Check active tasks before maintenance.

## Observability

| Signal | Endpoint | Use |
|---|---|---|
| Liveness | `GET /health` | Process is up; restart policy. |
| Readiness | `GET /ready` | Data dirs exist and state is writable; remove from rotation on 503. |
| Metrics | `GET /metrics` | Prometheus text; auth with `Authorization: Bearer <token>`. |
| Logs | stdout | JSON with `runbox`; access lines carry `request_id`, status, bytes, duration. |

Alert on:

- readiness failures;
- `5xx` rate and `4xx` auth failures;
- `runbox_exec_errors_total{reason="timeout"}` and `{reason="busy"}`;
- disk usage on the workspace volume;
- container restarts and OOM kills;
- startup failure with `missing required Linux capabilities`.

## Runbooks

### Startup exits with missing capabilities

Add `CHOWN`, `FOWNER`, `SETUID`, `SETGID`, `DAC_OVERRIDE`, `KILL` to the
container. Do not use `RUNBOX_ALLOW_MISSING_CAPS=1` in production: without
`KILL`, timeouts return while commands keep running.

### `/ready` returns 503

The data root or state directory is missing or not writable. Check the
`/workspace` volume mount, ownership and disk space. Recreate the container only
after the volume is writable.

### `409 busy`

Check node and identity admission limits, queue depth and available resources. A zero queue rejects excess work immediately. Workspace deletion also returns busy while operations are active. Coordinate conflicting writes in the caller.

### Timeout

A command exceeded `RUNBOX_MAX_TIMEOUT` (or the request timeout). The process
group is killed; the client gets `409 timeout`. Split the command or raise the
limit deliberately. A missing `KILL` capability makes the kill fail, and the
error says so.

### Disk full

Check free bytes and inodes, archive required outputs, then reclaim unused data under the configured retention policy. Low-space thresholds can pause new allocations. Existing workloads can keep writing.

### `/metrics` returns 401

Configure the scraper with `Authorization: Bearer <token-with-metrics.read>`. The
endpoint is deliberately not public.

### Container runtime storage errors

Docker Desktop or containerd storage errors (`metadata.db: input/output error`,
snapshot failures) are host-runtime problems. Restart the runtime, check disk
and snapshot health, then recreate the container. Runbox does not manage the
container runtime.

## Multi-replica

Run one writer per volume. Avoid round-robin routing to separate standalone runners. Use [cluster routing](https://github.com/xy200303/runbox/blob/228df19cef3410abaec0b76d6157008eb29610ee/docs/cluster-v0.4.0.zh-CN.md). If a Worker goes offline, restore its original volume under a fenced node before resuming traffic.

## Upgrade and rollback

Pin all SDK and service versions together. Test a separate deployment with fresh state, check readiness, and verify upload, command execution, download, streaming and terminal access. Coordinate writes when switching traffic. Keep the previous release and its own volumes available for rollback.

`RUNBOX_SHUTDOWN_TIMEOUT` controls how long in-flight requests may finish during
recreate; after that they are cancelled and their process groups are killed.

## Commercial readiness checklist

How to implement the volume quota and egress items is covered in
[deployment.md](deployment.md#egress-and-disk-limits).

- [ ] Tokens in a secret manager, gateway authentication and TLS in front.
- [ ] Capability set exactly as required; startup fails closed.
- [ ] Read-only root, tmpfs, volume, memory/CPU/pids limits.
- [ ] Real volume quota and disk alerting.
- [ ] Egress policy.
- [ ] `/ready` in the orchestrator, `/metrics` scraped, logs collected.
- [ ] Alerts for readiness, 5xx, busy, timeout, disk and restarts.
- [ ] Retention policy agreed with the application.
- [ ] gVisor or one container per trust domain for hostile tenants.
- [ ] Backup policy only for data that is the sole copy.
- [ ] Upgrade and rollback rehearsed; smoke test automated.
