# Runbox Go SDK

Pure-Go (`CGO_ENABLED=0`) client and management SDK for [Runbox](https://runbox.xyun.dev), a self-hosted persistent Linux workspace sandbox for AI agents.

```sh
go get github.com/xy200303/runbox/sdk/go@latest
```

```go
import "github.com/xy200303/runbox/sdk/go/runbox"
```

## Layout

```text
sdk/go/
├── go.mod                      # Standalone minimal module (only coder/websocket + official MCP SDK)
├── LICENSE
├── runbox/                     # Public SDK package (`package runbox`)
│   ├── doc.go                  # Package overview, SDKVersion, defaults & Backend contract
│   ├── client.go               # Client, Run/Exec, streaming file uploads/downloads, archives & presign
│   ├── agent.go                # Sessions, background jobs, text/patch edits, NDJSON stream, PTY & MCP
│   ├── admin.go                # AdminClient: business space tokens, policies, workloads & cluster nodes
│   ├── routing.go              # Cluster route resolver, singleflight cache & read-only Worker retry
│   ├── types.go                # Public request/response models & Identity/Path validators
│   └── errors.go               # *Error & typed HTTP status constructors
├── internal/
│   └── wire/                   # Private RFC 5987 header, multipart manifest & auth transport helpers
└── examples/
    ├── quickstart/main.go      # Command execution, text editing & fast-channel file download
    └── spaces/main.go          # Multi-space token provisioning & isolated workspace execution
```

## Quick start

Use the same client for single hosts and clusters. With a token and an HTTPS Server origin,
the SDK checks `GET /v1/capabilities` on the first sandbox request and caches the result for one minute.
When `features.routes` is true, it resolves the assigned Worker and sends commands and files directly
to that host. Set `DisableDirect: true` if your backend can reach only the Server.
Plain HTTP Worker routing requires `AllowHTTPCluster: true` and should be limited to trusted test networks.

Both `Client` and `AdminClient` connect to Runbox's unified `:8099` port. Reuse one `*runbox.Client` across goroutines and derive per-user handles with `WithIdentity`:

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/xy200303/runbox/sdk/go/runbox"
)

func main() {
	ctx := context.Background()
	client, err := runbox.NewClient(runbox.ClientOptions{
		BaseURL:  "http://127.0.0.1:8099",
		Token:    os.Getenv("RUNBOX_TOKEN"),
		Identity: runbox.NewIdentity("alice"),
	})
	if err != nil {
		log.Fatal(err)
	}

	res, err := client.Run(ctx, runbox.ExecRequest{
		Command: "mkdir -p out && python3 -c 'print(6 * 7)' | tee out/answer.txt",
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("exit=%d stdout=%s", res.ExitCode, res.Stdout)
}
```

Use `TextRange{MaxLines: 120, MaxTokens: 2048}` for a text page.
For a bounded WebSocket terminal, pass `Event{MaxOutputLines: 120, MaxOutputTokens: 2048}`
at startup. Live output continues. The exit preview keeps the most recent
text within both limits. Set `LogOnOverflow: true` to save the terminal
transcript only on overflow. Tokens use `o200k_base`.

`ExecRequest` also accepts `MaxOutputLines`, `MaxOutputTokens` and `OutputLog`.
When either limit is exceeded, Runbox saves the complete output to a workspace
log and returns `LogPath`, `OutputLines`, `OutputBytes` and `OutputTruncated`;
`OutputLog` always saves the full output at the given workspace path. Streamed
commands stop sending output events at the limit and return `OutputPreview`.
See [the API guide](../../docs/agent-api.md#output-limits-and-logs).

## Business space isolation

Each space-bound `RUNBOX_TOKEN` (`rb_<space>_...`) maps directly to an isolated host directory and container configuration—callers pass only `BaseURL`, `Token`, and `Identity`:

```go
admin, err := runbox.NewAdminClient(runbox.AdminClientOptions{
	BaseURL: "http://127.0.0.1:8099",
	Token:   os.Getenv("RUNBOX_TOKEN"), // Master token
})
if err != nil {
	log.Fatal(err)
}

biSpace, err := admin.CreateSpaceToken(ctx, runbox.SpaceSpec{
	Name:         "bi",
	WorkspaceDir: "/data/bi",
	Isolated:     true,
	Image:        "full",
	CPUs:         4,
	MemoryMB:     4096,
})
if err != nil {
	log.Fatal(err)
}

biClient, _ := runbox.NewClient(runbox.ClientOptions{
	BaseURL:  "http://127.0.0.1:8099",
	Token:    biSpace.Token,
	Identity: runbox.NewIdentity("analyst-01"),
})
```

Switch container tiers per call without changing workspace state:

- `client.WithIsolation(runbox.IsolationDedicated)` — per-identity container with idle sleep and Wake-on-Traffic
- `client.WithIsolation(runbox.IsolationEphemeral)` — one-shot `--network=none` container (uses gVisor `runsc` when installed)
- `client.WithStatelessEphemeral()` — pre-warmed one-shot container with zero persistent workspace disk touch

## Agent sessions, jobs, PTY & MCP

- **Stateful interpreters**: `CreateSession`, `ExecSession`, `Session`, `Sessions`, `CloseSession` (`shell`, `python`, `node`)
- **Background jobs**: `StartJob`, `JobOutput` (long-poll incremental offset), `Job`, `Jobs`, `StopJob`
- **Structured file & Git tools**: `ReadText`, `WriteText`, `EditText`, `ApplyPatch`
- **Streaming & interactive PTY**: `Stream` (NDJSON stdout/stderr), `OpenTerminal` (WebSocket PTY resize/input/interrupt)
- **Official MCP session**: `ConnectMCP` returns an authenticated `*mcp.ClientSession` over `/mcp`
- **Browser direct I/O**: `Presign` issues a single-use HMAC-signed `PUT` or `GET` URL for `/v1/path` without exposing `RUNBOX_TOKEN`

## Errors

All API and transport failures return `*runbox.Error`:

```go
var apiErr *runbox.Error
if errors.As(err, &apiErr) {
	switch apiErr.Code {
	case "busy":    // gateway concurrency or queue limit reached
	case "timeout": // command exceeded ExecRequest.Timeout
	}
}
```

## Versions & Tests

This module lives under `sdk/go` in the repository, so releases publish both `vX.Y.Z` and the Go submodule tag `sdk/go/vX.Y.Z`. Release notes live in [CHANGELOG.md](../../CHANGELOG.md).

```sh
cd sdk/go && go test -race ./...
```
