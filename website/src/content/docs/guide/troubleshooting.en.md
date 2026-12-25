---
icon: LifeBuoy
title: Troubleshooting
description: Locate failures across your application, Admin, Controller and Workers. Check credentials, routing, file access and concurrency.
---

## Identify the destination first

Record the method, path, status, `X-Request-Id`, time and node. Omit Authorization headers, cookies, join commands and signed URL query strings.

| Symptom | Check | Action |
| --- | --- | --- |
| `401` or `403` | Destination, token purpose and scope | [Match clients to ports](/en/guide/clients), then check expiry and namespace access |
| Admin UI unavailable | Listener and proxy to 8100 | Enable the UI and use same-origin HTTPS preserving Host and Origin |
| Command runs but a file is missing | Upload and execution identities | Compare namespace, identity, relative path and case. Check `pwd` and `ls -la` |
| `409 busy` | Running, queued and rejected requests | Slow submissions and adjust concurrency to spare capacity |
| Missing artifact list | `out/` and `skip_outputs` | Download the known path or re-enable discovery |
| Host container pool not ready or `503` | Docker daemon, pool image or `runsc` UDS config | Run `sudo runbox doctor`, `sudo runbox status` and `sudo runbox logs -f` on the host |

## Primary / Controller works but the assigned host fails

A route only identifies the destination host. From the SDK host check DNS, port and certificate for `RUNBOX_ADVERTISE_URL`. Inspect approval, heartbeat, container pool image and volume status in [Admin](/en/guide/operations) or via `sudo runbox status`. An existing identity remains bound to its volume during an unplanned outage; before planned maintenance, live-migrate workspaces via **Migrate** in Admin or `sudo runbox relocate`.

After a lost response, check jobs, logs or files before repeating a command. For long work, use a [background job](/en/guide/agent) and save its ID to read output later.

## Browser upload fails

1. Distinguish authorization, OPTIONS preflight and PUT in the network panel. Allow OPTIONS through the proxy and use HTTPS for both origins.
2. For `403` check the exact Origin and preserve the complete signed URL. For `401` check expiry and prior use.
3. For `413` compare file size against link, service and proxy limits. For `415` send raw bytes as `application/octet-stream`.
4. Check the result of an interrupted upload before [requesting another link](/en/guide/transfers).
