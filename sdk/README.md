# Runbox SDKs

Use matching **v0.4.0** clients and servers. See the [standalone guide](../docs/standalone-v0.4.0.zh-CN.md).

| Language | Install | Source |
|---|---|---|
| Go | `go get github.com/xy200303/runbox/sdk/go` | [`sdk/go`](go) |
| Python | `pip install runbox-sdk` | [`sdk/python`](python) |
| Node | `npm install runbox-sdk` | [`sdk/node`](node) |

All three clients use bearer tokens. A workspace request sends
`X-Runbox-Identity` and, for a tenant, `X-Runbox-Namespace`. Uploads, command
attachments and downloads use the caller's exact workspace-relative path.

Use a separate `AdminClient` on the management URL. Each client supports
listing, issuing, rotating and revoking tokens and reading audit events, and viewing or changing gateway settings.
Do not pass a management token to the execution client.

By default the caller controls parallelism. Requests sharing an identity can run concurrently. Use distinct output paths for parallel tasks and coordinate edits to the same file in the caller.

Go lives in the root Go module. Python and Node are packaged independently and
released from `.github/workflows/release.yml`.


[See the method matrix](../docs/agent-api.md#reusable-interpreters) for reusable interpreters.
Management clients expose OpenAPI, cleanup preview, resource policies, node recovery and placement.
See [cluster operations](../docs/cluster-v0.4.0.zh-CN.md) and [the console](../docs/console-v0.4.0.zh-CN.md).
