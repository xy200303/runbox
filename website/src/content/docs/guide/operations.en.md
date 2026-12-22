---
icon: SlidersHorizontal
title: Admin console
description: Enable a private management listener, sign in with a token, tune resource policies and connect a platform using OpenAPI.
---

## Sign in

Set a random `RUNBOX_TOKEN` in a private `.env` file in the repository root. Standalone mode defaults to SQLite and an in-memory cache. The management overlay binds the admin port to host loopback.

```bash
docker compose -f docker-compose.yml -f deploy/compose.admin.yml up -d --build
docker compose exec runbox runboxd admin token show
```

If you omitted `RUNBOX_ADMIN_TOKEN`, claim the initial token once in a trusted terminal. Point a private HTTPS reverse proxy at port 8100 and sign in with the admin token. The console uses a short-lived cookie and a CSRF token. Keep the business listener separate.

## Change settings online

- Check running operations, mean queue wait, rejection rate and storage warnings. Select a namespace to see resource usage and sample coverage for active identities.
- Node and identity concurrency default to unlimited. Queue capacity defaults to zero. Coordinate conflicting writes in your application.
- Identity overrides take priority over namespace and global defaults. Running jobs retain their original limits. Preview shorter retention periods before saving. Cleanup skips active workspaces.
- Per-identity memory, CPU and PID limits need delegated Linux cgroup v2. Network modes and bandwidth limits also need eBPF. Default Compose runs without these capabilities.

## Integrate a platform

Use an independent `AdminClient` with a management token. Download the OpenAPI 3.1 document from the management listener.

```bash
curl -fsS "$RUNBOX_ADMIN_URL/admin/v1/openapi.json" \
  -H "Authorization: Bearer $RUNBOX_ADMIN_TOKEN" -o runbox-admin.json
```

Scope operators by permission and namespace. Inspect `GET /admin/v1/audit` for changes. In [cluster mode](/en/guide/cluster), the console also generates Worker join commands.
