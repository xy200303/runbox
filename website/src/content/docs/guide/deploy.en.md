---
icon: Server
title: Deployment and hardening
description: Compare the three Runbox images, persist SQLite and workspaces, configure a reverse proxy and set container resource limits.
---

## Host package and Docker images

Install the `runbox` package (`runbox` CLI + `runboxd` systemd service) on Debian/Ubuntu (`.deb`) or RHEL/Rocky/Fedora (`.rpm`) via the bilingual interactive wizard (supports `--port` / `--admin-port`, automatic port-conflict detection, and `-y` unattended automation; mainland China hosts can use `https://gitee.com/xiaoyun2003/runbox/raw/main/deploy/install.sh`):

```bash
curl -fL --progress-bar https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh -o install.sh && sudo sh install.sh
```

After setup completes, inspect daemon and container pool readiness:

```bash
sudo runbox status
sudo runbox doctor
```

Manage the host lifecycle directly through `runbox`: `sudo runbox start|stop|restart|logs -f`, `sudo runbox setup`, `sudo runbox mode standalone --port 18099 --restart`, `sudo runbox mirror --reload`, `sudo runbox cluster init`, and `sudo runbox token --raw`. On first startup `runboxd` automatically pulls `xy200303/runbox:v0.5.1`. Switch variants anytime with `sudo runbox pull minimal --save`, or build `.deb` and `.rpm` packages from source with `make package`.

| Pinned tag | Rolling tag | Contents |
| --- | --- | --- |
| `v0.5.1-minimal` | `latest-minimal` | Python, Node.js, Git, rg, fd, grep, diff, patch and PDF extraction |
| `v0.5.1-toolbox` | `latest-toolbox` | Minimal plus compilers, development headers, pytest, Black, TypeScript and Prettier |
| `v0.5.1` | `latest` | Toolbox plus LibreOffice, Pandoc, scientific Python, Chinese fonts, XeLaTeX and latexmk |

Use [xy200303/runbox](https://hub.docker.com/r/xy200303/runbox/tags) with the [Docker command](/en/guide/quickstart). To build from source, clone the repository, copy `.env.example` to `.env` and set `RUNBOX_TOKEN` to a fresh secret. Run `docker compose up -d --build` for full or build a single target directly.

```bash
docker build -f deploy/Dockerfile.toolbox -t runbox:toolbox .
```

## Preserve state and enable gVisor

Each host owns a dedicated `RUNBOX_ROOT` directory (`/var/lib/runbox` for Linux packages, `/workspace` for single-container runs). Keep `.runbox-volume`, `workspaces/` (`0711` parent with `0700` per-identity roots) and `state/` (`0700`) together. Stop the service (`sudo runbox stop`) for a consistent cold backup or use SQLite's online backup API with a coordinated filesystem snapshot.

Container executors start as root and drop to each identity's UID with a read-only root filesystem, restricted capabilities and `/tmp` tmpfs. To run `ephemeral` containers under gVisor (`runsc`), enable `--host-uds=create` in `/etc/docker/daemon.json`, reload Docker and verify with `sudo runbox doctor`:

```json
{
  "runtimes": {
    "runsc": {
      "path": "/usr/local/bin/runsc",
      "runtimeArgs": ["--host-uds=create"]
    }
  }
}
```

## Configure the gateway

- Terminate TLS and inject the business token and [identity](/en/guide/identity) after authentication.
- Forward WebSocket upgrades for `/v1/terminal`. Disable response buffering for `/v1/exec/stream` and archive downloads. Stream uploads directly to Runbox.
- Limit outgoing connections at the host or network level. Identities share the network namespace.
- Set free-space and inode thresholds for new placements. Enforce hard limits on the volume. Concurrency defaults to caller control.

## Monitor and upgrade

Use `GET /ready` for readiness and authenticated `GET /metrics` for Prometheus. Set `RUNBOX_LOG_FORMAT=json` to correlate request IDs. Upgrades from v0.4.x to v0.5.0 keep the existing database and workspace layout in place (tightening identity directories to `0700` on startup); only upgrades from v0.3 or earlier require a fresh volume. Promote any standalone host in-place to a cluster Primary with `sudo runbox cluster init`. See [cluster deployment](/en/guide/cluster) for multi-host routing and live migration.

[Production checklist](https://github.com/xy200303/runbox/blob/main/docs/production.md)
