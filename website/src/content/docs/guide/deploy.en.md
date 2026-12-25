---
icon: Server
title: Deployment and hardening
description: Compare the three Runbox images, persist SQLite and workspaces, configure a reverse proxy and set container resource limits.
---

## Host package and Docker images

Install the `runbox` package (`runbox` CLI + `runboxd` systemd service) on Debian/Ubuntu (`.deb`) or RHEL/Rocky/Fedora (`.rpm`):

```bash
curl -fsSL https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh | sudo sh
sudo runbox doctor
```

On first startup `runboxd` automatically pulls `xy200303/runbox:v0.5.0`. Switch variants anytime with `sudo runbox pull minimal --save`, or build `.deb` and `.rpm` packages from source with `make package`.

| Pinned tag | Rolling tag | Contents |
| --- | --- | --- |
| `v0.5.0-minimal` | `latest-minimal` | Python, Node.js, Git, rg, fd, grep, diff, patch and PDF extraction |
| `v0.5.0-toolbox` | `latest-toolbox` | Minimal plus compilers, development headers, pytest, Black, TypeScript and Prettier |
| `v0.5.0` | `latest` | Toolbox plus LibreOffice, Pandoc, scientific Python, Chinese fonts, XeLaTeX and latexmk |

Use [xy200303/runbox](https://hub.docker.com/r/xy200303/runbox/tags) with the [Docker command](/en/guide/quickstart). To build from source, clone the repository, copy `.env.example` to `.env` and set `RUNBOX_TOKEN` to a fresh secret. Run `docker compose up -d --build` for full or build a single target directly.

```bash
docker build -f deploy/Dockerfile.toolbox -t runbox:toolbox .
```

## Preserve state

Mount a dedicated volume at `/workspace`. Keep `.runbox-volume`, `workspaces/` and `state/` together. Stop the service for a consistent cold backup or use SQLite's backup API with a coordinated filesystem snapshot. Copying only a live `runbox.db` can omit WAL data.

The runner starts as root and drops to each identity's UID. Keep the read-only root filesystem, restricted capabilities and temporary mount from the quick start. Limit CPU, memory and process count at the container level. Use the [Admin](/en/guide/operations) to set identity limits on nodes with cgroup delegation.

## Configure the gateway

- Terminate TLS and inject the business token and [identity](/en/guide/identity) after authentication.
- Forward WebSocket upgrades for `/v1/terminal`. Disable response buffering for `/v1/exec/stream` and archive downloads. Stream uploads directly to Runbox.
- Limit outgoing connections at the host or network level. Identities share the network namespace.
- Set free-space and inode thresholds for new placements. Enforce hard limits on the volume. Concurrency defaults to caller control.

## Monitor and upgrade

Use `GET /ready` for readiness and authenticated `GET /metrics` for Prometheus. Set `RUNBOX_LOG_FORMAT=json` to correlate request IDs. Drain jobs before upgrades. Use a fresh database and volume when upgrading from v0.3. Export and reimport files under the correct identities. Jobs, interpreter sessions and in-memory logs end on restart. See [cluster deployment](/en/guide/cluster) for multi-node routing.

[Production checklist](https://github.com/xy200303/runbox/blob/main/docs/production.md)
