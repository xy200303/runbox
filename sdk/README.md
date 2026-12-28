# Runbox SDKs

Official client and management SDKs for Runbox. Each SDK lives in its own standalone package/module with zero server dependencies:

| Language | Install | Import | Source |
| --- | --- | --- | --- |
| Go | `go get github.com/xy200303/runbox/sdk/go@latest` | `import "github.com/xy200303/runbox/sdk/go/runbox"` | [`sdk/go`](go) |
| Python | `python -m pip install runbox-sdk` | `from runbox import Client, AdminClient` | [`sdk/python`](python) |
| Node.js | `npm install runbox-sdk` | `import { Client, AdminClient } from 'runbox-sdk'` | [`sdk/node`](node) |

Both `Client` and `AdminClient` connect to the unified `:8099` port by default:

| Task | Client | Default URL | Credential |
| --- | --- | --- | --- |
| Commands, files, sessions, jobs, PTY, MCP, presigned URLs | `Client` | `http://127.0.0.1:8099` | Space `RUNBOX_TOKEN` (`rb_<space>_...`) or Master `RUNBOX_TOKEN`, plus an `Identity` |
| Space tokens, policies, settings, audit, cluster nodes & live migration | `AdminClient` | `http://127.0.0.1:8099` | Master `RUNBOX_TOKEN` |

With an HTTPS Server origin and a token, `Client` discovers `features.routes` automatically. In a cluster, it resolves each workspace on the Server and uses a short-lived token for direct Worker traffic. `AdminClient` always connects to the configured Admin endpoint.

- `sdk/go` is an independent pure-Go (`CGO_ENABLED=0`) module (`github.com/xy200303/runbox/sdk/go`) tagged as `sdk/go/vX.Y.Z` so `go get` never downloads daemon dependencies (`gorm`, `sqlite`, `gin`, or Admin UI assets).
- `sdk/python` and `sdk/node` are published independently to PyPI and npm from `.github/workflows/release.yml`.

See [initialization examples in all three languages](https://runbox.xyun.dev/en/guide/clients), [Spaces & tokens](https://runbox.xyun.dev/en/guide/tokens), and [Browser presigned uploads](https://runbox.xyun.dev/en/guide/transfers).

## Group shared folders

Use `AdminClient.Group(name).Shared()` in Go, `admin.group(name).shared` in Python and Node.js, and the group's `EnsureMount`, `ensure_mount` or `ensureMount` to publish. The regular `Client` reads mounted paths in its workspace. [See three examples, permissions and sync behavior](../docs/shared-directories.md).
