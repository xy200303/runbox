---
icon: UserRound
title: Identities and isolation
description: Choose identity headers, understand persistent Linux UID allocation, and configure a gateway for a shared Runbox container.
---

Runbox maps one identity to one Linux UID, home directory and persistent workspace. Requests that reuse an identity see files created by earlier requests. Independent commands start fresh shells. A WebSocket terminal keeps the same shell alive.

## Choose one identity format

| Header | Allowed value |
| --- | --- |
| `X-Runbox-Identity` | A single opaque token of 1–256 visible ASCII characters without spaces |
| `X-Runbox-Namespace` and `X-Runbox-Principal` | Both required, each 1–128 characters in `[A-Za-z0-9._-]` |

Sending both formats or an incomplete pair returns `400`. Runbox normalizes the identity, then uses a SHA-256 digest as the workspace key. Use stable, opaque identifiers.

## Persist the mapping

The default UID pool runs from 20000 through 62000. Runbox records allocations in `/workspace/state/runbox.db`. Mount the whole `/workspace` volume to preserve this mapping alongside `workspaces/<identity-key>/`. Each workspace has separate `files/`, `out/`, `.tmp/`, package prefixes and caches.

Deleting a workspace or expiring an identity reclaims its UID after process cleanup. Active jobs or a terminal can prevent deletion. Foreground commands for one identity are serialized. Jobs and terminals may overlap, so callers must coordinate writes.

## Trust boundary

All identities share a kernel and container namespaces. Use this model for trusted or semi-trusted automation. Add a stronger isolation layer for mutually hostile tenants.

The bearer key grants access to every identity. Keep it on your backend. Strip incoming identity headers at the gateway and derive exactly one identity from the authenticated session. Read the [deployment guide](/en/guide/deploy) before exposing a service.
