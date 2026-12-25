---
title: Client and AdminClient
icon: Blocks
description: Compare Python, Node.js and Go initialization, ports, credentials and identities for execution and administration.
---

## Which client runs code?

**For code and files, create a single `Client`.** We call it `sandbox`. Reserve `AdminClient`, named `admin` below, for your platform's management service.

| Task | Instance | Default port | Required information |
| --- | --- | --- | --- |
| Run, upload, edit or open a terminal | `sandbox` | 8099 | Business token and identity, optional namespace |
| Inspect limits, set policies or manage nodes | `admin` | 8100 | Admin token with the relevant permission |

[Install your SDK](/en/guide/quickstart). Supply only the origin. The SDK adds `/v1` or `/admin/v1`. The first half of each example prints `ok`. The second reads the queue limit, which defaults to `0`. Before running that half, [enable Admin](/en/guide/operations) and set `RUNBOX_ADMIN_TOKEN` on the platform backend. Omit that part and the Admin credential from an ordinary agent service.

## Python

```python
import os
from runbox import Client, AdminClient

sandbox = Client(
    base_url="http://127.0.0.1:8099",
    token=os.environ["RUNBOX_TOKEN"],
    identity="alice",
    namespace="acme",
)
print(sandbox.exec("printf ok")["stdout"])

admin = AdminClient(
    base_url="http://127.0.0.1:8100",
    token=os.environ["RUNBOX_ADMIN_TOKEN"],
)
print(admin.get_settings()["effective"]["max_queue"])
```

## Node.js

```js
import { Client, AdminClient } from 'runbox-sdk'

const sandbox = new Client({
  baseUrl: 'http://127.0.0.1:8099',
  token: process.env.RUNBOX_TOKEN,
  identity: 'alice',
  namespace: 'acme',
})
console.log((await sandbox.exec('printf ok')).stdout)

const admin = new AdminClient({
  baseUrl: 'http://127.0.0.1:8100',
  token: process.env.RUNBOX_ADMIN_TOKEN,
})
console.log((await admin.getSettings()).effective.max_queue)
```

## Go

```go
package main

import (
    "context"
    "fmt"
    "os"

    runbox "github.com/xy200303/runbox/sdk/go"
)

func main() {
    ctx := context.Background()
    sandbox, err := runbox.NewClient(runbox.ClientOptions{
        BaseURL:  "http://127.0.0.1:8099",
        Token:    os.Getenv("RUNBOX_TOKEN"),
        Identity: runbox.ScopedIdentity("acme", "alice"),
    })
    if err != nil { panic(err) }
    result, err := sandbox.Run(ctx, runbox.ExecRequest{Command: "printf ok"})
    if err != nil { panic(err) }
    fmt.Println(result.Stdout)

    admin, err := runbox.NewAdminClient(runbox.AdminClientOptions{
        BaseURL: "http://127.0.0.1:8100",
        Token:   os.Getenv("RUNBOX_ADMIN_TOKEN"),
    })
    if err != nil { panic(err) }
    settings, err := admin.GetSettings(ctx)
    if err != nil { panic(err) }
    fmt.Println(settings.Effective.MaxQueue)
}
```

## Adapt for identities, isolation tiers and clusters

- For an unscoped identity, omit `namespace` in Python and Node.js or use `runbox.NewIdentity("alice")` in Go. [Identity and workspaces](/en/guide/identity) explains why this opens a different directory.
- Python takes an identity string at construction. Go accepts an Identity object. Reuse clients for a given identity to reuse connections.
- Select a container pool tier without opening a new connection pool: `sandbox.with_isolation("dedicated")` or `sandbox.with_stateless_ephemeral()` in Python, `sandbox.withIsolation('dedicated')` or `sandbox.withStatelessEphemeral()` in Node.js, and `sandbox.WithIsolation(runbox.IsolationDedicated)` or `sandbox.WithStatelessEphemeral()` in Go.
- For multiple hosts, set the execution URL to the Primary (or Controller) and enable cluster mode (`cluster=True` / `cluster: true` / `Cluster: true`). Keep the Admin URL separate. [See the routing diagram](/en/guide/cluster).
