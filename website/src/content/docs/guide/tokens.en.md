---
icon: KeyRound
title: Which token do I need?
description: Business and Admin tokens, four cluster credentials and optional one-file authorization explained by role and lifetime.
---

## Start with your application

**An application that runs code needs one business token.** Give a separate Admin token to the management service if it also operates Runbox. The system has two API grant purposes, four cluster credentials and one optional file-transfer authorization.

| Setting | Holder | Purpose |
| --- | --- | --- |
| `RUNBOX_TOKEN` | Application backend using `Client` | Commands, files and route discovery within its grant |
| `RUNBOX_ADMIN_TOKEN` | Operator or platform using `AdminClient` | Admin sign-in or authorized settings, nodes, grants and audit requests |

Two backends may hold different business tokens. If both can access `acme` and choose `alice`, they open the same workspace. Rotating a token leaves files in place. To isolate projects, choose [distinct identities](/en/guide/identity).

## Cluster credentials

| Credential | Holder | Operator action |
| --- | --- | --- |
| Join token | A new Worker | Generate a join command in Admin. A shared value can be reused. Rotation affects future registrations |
| Node token | Registered Worker reporting heartbeats | Automatically persisted on the state volume |
| Worker access token (JWT) | SDK connecting to the assigned Worker | Automatic refresh. Valid for up to 15 minutes, bounded by the parent grant |
| Restore token | Worker restoring an existing volume | Issue during relocation. Single use within 15 minutes |

`RUNBOX_JOIN_KEY` protects stored join credentials. It is never sent as a request credential. See [cluster routing and registration](/en/guide/cluster).

## What reaches a browser?

A backend can issue a [one-use file URL](/en/guide/transfers) restricted to method, path, size and optionally an HTTPS origin. This is the same authorization category as a single-use transfer token. No additional key configuration is needed. Keep Worker JWTs private because they may grant command execution.

Admin sign-in creates a short-lived cookie session. The UI also sends `X-CSRF-Token` on mutations. Platform integrations use the Admin token directly.

## Rotate without moving workspaces

1. Issue a new grant with the required permissions and namespace scope.
2. Read a known file using the same identity, or read settings for an Admin integration.
3. Update your deployment and confirm the switch. Revoke the old grant and check the audit log. Revoke a leaked grant immediately.
