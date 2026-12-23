# Runbox SDKs

Use matching **v0.4.1** clients and servers. See the [standalone guide](../docs/standalone-v0.4.0.zh-CN.md).

| Language | Install | Source |
|---|---|---|
| Go | `go get github.com/xy200303/runbox/sdk/go` | [`sdk/go`](go) |
| Python | `pip install runbox-sdk` | [`sdk/python`](python) |
| Node | `npm install runbox-sdk` | [`sdk/node`](node) |

All three clients use bearer tokens. A workspace request sends
`X-Runbox-Identity` and, for a tenant, `X-Runbox-Namespace`. Uploads, command
attachments and downloads use the caller's exact workspace-relative path.

| Task | Client | Default URL | Credential |
| --- | --- | --- | --- |
| Commands, files, sessions, presigned links | `Client` (`sandbox`) | `http://127.0.0.1:8099` | `RUNBOX_TOKEN` and an identity |
| Settings, audit, grants, nodes | `AdminClient` (`admin`) | `http://127.0.0.1:8100` | `RUNBOX_ADMIN_TOKEN` |

Pass the service origin without an API prefix. [Initialization examples in all three languages](https://runbox.xyun.dev/en/guide/clients). A backend can issue one-use [browser URLs](../docs/api.md#post-v1transfers) with Go `sandbox.Presign`, Python `sandbox.presign` or Node `sandbox.presign`. Never pass the cluster route or a service credential to a browser.

By default the caller controls parallelism. Requests sharing an identity can run concurrently. Use distinct output paths for parallel tasks and coordinate edits to the same file in the caller.

Go lives in the root Go module. Python and Node are packaged independently and
released from `.github/workflows/release.yml`.


[See the method matrix](../docs/agent-api.md#reusable-interpreters) for reusable interpreters.
Management clients expose OpenAPI, cleanup preview, resource policies, node recovery and placement.
See [cluster operations](../docs/cluster-v0.4.0.zh-CN.md) and [the Admin UI](../docs/admin-v0.4.0.zh-CN.md).
