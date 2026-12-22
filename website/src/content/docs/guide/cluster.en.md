---
icon: Network
title: Direct Worker routing
description: Deploy a Controller and several Workers with a shared join token. SDKs cache routes and send commands and file streams directly to Workers.
---

## Data flow

Each identity has one assigned Worker. On first use, the SDK sends a business token, identity and optional namespace to `POST /v1/routes/resolve` on the Controller. Files, commands, jobs, sessions, terminals and MCP then go directly to the Worker. An access token lasts up to 15 minutes.

```python
import os
from runbox import Client

with Client("https://control.example.com", os.environ["RUNBOX_TOKEN"],
            "alice", namespace="acme", cluster=True) as client:
    with open("report.tex", "rb") as source:
        client.upload_stream("project/report.tex", source)
    print(client.exec("wc -c project/report.tex")["stdout"])
```

Use `Cluster: true` in Go or `cluster: true` in Node.js. After a lost command or upload response, confirm the outcome before retrying.

## Add a Worker

1. Set `RUNBOX_ROLE=controller` with PostgreSQL, Redis, a private persistent state volume, a trusted HTTPS origin and separate business and admin credentials. Set `RUNBOX_JOIN_KEY` to 32 random bytes in hex at initialization. You may provide a fixed `RUNBOX_JOIN_TOKEN`.
2. Generate the join command in the [console](/en/guide/operations). Workers reach the Controller at `RUNBOX_CONTROLLER_URL`. Set `RUNBOX_ADVERTISE_URL` to the HTTPS origin the SDK can reach directly.
3. Each Worker needs its own persistent volume. Inject the join token at first start. Rotation affects new registrations. Once approved and healthy the Worker can receive placements.

## Recover a volume

Drain the Worker, suspend existing clients and stop the source. Confirm that the old host has lost write access. Move or restore the entire volume offline, preserving the marker, SQLite database and UIDs. Wait at least five seconds past lease expiry. Confirm the original volume ID and destination in the console. Start the new host with the single-use `RUNBOX_RESTORE_TOKEN` in place of the join token. Remove the variable after registration. Verify files and policy receipts before resuming placement.
