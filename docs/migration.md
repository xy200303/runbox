# Upgrading Runbox

## v0.4.x to v0.5.0 (in-place compatible)

Upgrades from v0.4.0 or v0.4.1 to v0.5.0 preserve the existing SQLite or PostgreSQL database, `.runbox-volume` marker, UID mappings and workspace directories without re-importing files:

- **Permissions**: on startup v0.5.0 automatically tightens each `workspaces/<hash>` directory from `0750` to `0700` while keeping parent `workspaces/` at `0711`.
- **Moving from a single Docker container to the Linux host package**: stop the v0.4.x container, copy or mount its `/workspace` volume contents (`.runbox-volume`, `state/`, `workspaces/`) into `/var/lib/runbox` preserving numeric UIDs (`cp -a` / `rsync -aHAX`), install `runbox` via `deploy/install.sh` (or `.deb`/`.rpm`), and start `sudo runbox start`.
- **Promoting standalone to a multi-host cluster**: run `sudo runbox cluster init --advertise https://node1.example.com:8099 --restart`. All pre-existing standalone identities are automatically bound to the Primary host in SQLite so adding Workers via `sudo runbox join` never strands existing workspaces.
- **SDK compatibility**: update Go, Python and Node.js SDKs to `0.5.0` together with the server to use per-call `isolation` (`shared`, `dedicated`, `ephemeral`), `stateless` warm pools, and live migration APIs.

---

## Cut over from v0.3.x to v0.4.0+

Use a new volume and a new database. Keep the previous service, its matching SDKs and its data available until cutover succeeds. The [earlier migration notes](https://github.com/xy200303/runbox/blob/v0.3.0/docs/migration.md) cover the original sandbox.

## Prepare

1. Inventory callers, namespaces, identities, file paths and artifacts that must survive. Export required files using the running service before switching versions.
2. Build the [image](deployment.md) and all clients from the same release. Start a separate instance. The root Compose file uses `runbox-workspace-v04`. For PostgreSQL, provision separate state. Leave existing database files and volume markers untouched.
3. Inject `RUNBOX_TOKEN` for business operations. Enable the [management listener](https://github.com/xy200303/runbox/blob/228df19cef3410abaec0b76d6157008eb29610ee/docs/admin-v0.4.0.zh-CN.md) separately. Keep its credentials out of application requests. Use scoped tokens for different callers.

## Admin naming

From v0.4.1, the source tree uses `admin/`, `make admin-build` and `make test-admin`. `RUNBOX_ADMIN_ENABLED` controls the listener. To keep the API and hide the UI, set `RUNBOX_ADMIN_UI_ENABLED=false`. The v0.4.0 image used `RUNBOX_CONSOLE_ENABLED=false`. Version 0.4.1 accepts the older variable if the new one is unset. Set both during a rolling update if the fleet includes older images.

## Update clients

- Always send `X-Runbox-Identity`. For tenants, also send `X-Runbox-Namespace`. Omit an absent namespace. Existing scoped integrations must move the former principal value into the identity header. Preserve case and reject duplicate headers.
- Import files under the intended identity using [relative paths](api.md). Verify downloaded bytes. The new service computes its own directory key and allocates ownership. Avoid copying old database rows, directory names or UID assignments.
- For clusters, give the SDK the HTTPS Server origin and a token. The SDK detects Worker routing automatically. Verify that the backend can connect to every advertised Worker over HTTPS. [Cluster guide](https://github.com/xy200303/runbox/blob/228df19cef3410abaec0b76d6157008eb29610ee/docs/cluster-v0.4.0.zh-CN.md)
- Coordinate conflicting writes and parallelism in the calling application. Use the resource gateway for explicit budgets. Set free-space alerts before loading existing workspaces.

## Switch and recover

Verify readiness, upload and download, commands, jobs, an interactive terminal and management permissions. Pause old writes for a final export, reconcile changed files, then switch the application and SDKs together. Reconnect terminals and recreate any required sessions.

If rollback is necessary, stop new writes, export changed files, and route traffic back to the original deployment with its matching clients and state. Never attach one volume to both releases. Reconcile changes explicitly before trying the cutover again.
