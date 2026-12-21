---
icon: Server
title: Deployment and hardening
description: Compare the three Runbox images, persist SQLite and workspaces, configure a reverse proxy and set container resource limits.
---

## Choose a Docker image

| Pinned tag | Rolling tag | Contents |
| --- | --- | --- |
| `v0.3.0-minimal` | `latest-minimal` | Python, Node.js, Git, rg, fd, grep, diff, patch and PDF extraction |
| `v0.3.0-toolbox` | `latest-toolbox` | Minimal plus compilers, development headers, pytest, Black, TypeScript and Prettier |
| `v0.3.0` | `latest` | Toolbox plus LibreOffice, Pandoc, scientific Python, Chinese fonts, XeLaTeX and latexmk |

Use [xy200303/runbox](https://hub.docker.com/r/xy200303/runbox/tags) with the [Docker command](/en/guide/quickstart). To build from source, clone the repository, copy `.env.example` to `.env` and set `RUNBOX_API_KEY` to a fresh secret. Run `docker compose up -d --build` for full or build a single target directly.

```bash
docker build -f deploy/Dockerfile.toolbox -t runbox:toolbox .
```

## Preserve state

Mount a dedicated volume at `/workspace`. Keep `workspaces/` and `state/` together. Stop the service for a consistent cold backup or use SQLite's backup API with a coordinated filesystem snapshot. Copying only a live `runbox.db` can omit WAL data.

The runner starts as root and drops to each identity's UID. Keep the read-only root filesystem, restricted capabilities and temporary mount from the quick start. Limit CPU, memory and process count at the container level. One identity can consume the container's budget.

## Configure the gateway

- Terminate TLS and inject the bearer key and [identity](/en/guide/identity) after authentication.
- Forward WebSocket upgrades for `/v1/terminal`. Disable response buffering for `/v1/exec/stream` and archive downloads. Stream uploads directly to Runbox.
- Limit outgoing connections at the host or network level. Identities share the network namespace.
- `RUNBOX_QUOTA_BYTES` checks disk usage before execution. A running command can exceed it. Enforce hard capacity on the underlying volume and size it for all active identities.

## Monitor and upgrade

Use `GET /ready` for readiness and authenticated `GET /metrics` for Prometheus. Set `RUNBOX_LOG_FORMAT=json` to correlate request IDs. Drain jobs before upgrades. A replacement container can reuse the volume, but running jobs and in-memory logs do not survive a restart.

[Production checklist](https://github.com/xy200303/runbox/blob/main/docs/production.md)
