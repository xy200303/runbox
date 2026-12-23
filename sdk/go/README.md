# Runbox Go SDK

Go client for [Runbox](https://runbox.xyun.dev), the lightweight sandbox for
agent commands and files. Reuse the HTTP client across requests. Terminal
sessions use coder/websocket. MCP sessions use the official Go SDK.

```bash
go get github.com/xy200303/runbox/sdk/go
```

The import path is `.../sdk/go`, the package name is `sandbox`.

## Quick start

Use the v0.4.1 server for presigned file URLs. Existing v0.4.0 installations can keep their data volumes.

For a cluster, set `Cluster: true` and pass the HTTPS Controller origin as the base URL.
The SDK resolves each identity once per cached route and sends data requests directly to the Worker.
Use `Resolve(ctx)` on the backend to get the Worker endpoint. Keep the returned access token private.
Only bodyless reads can be retried after a route refresh. Coordinate parallel writes in the caller.

```go
package main

import (
	"context"
	"fmt"
	"os"

	sandbox "github.com/xy200303/runbox/sdk/go"
)

func main() {
	client, err := sandbox.NewClient(sandbox.ClientOptions{
		BaseURL:  "http://localhost:8099",
		Token:    os.Getenv("RUNBOX_TOKEN"),
		Identity: sandbox.ScopedIdentity("team-a", "user-42"),
	})
	if err != nil {
		panic(err)
	}

	result, err := client.Run(context.Background(), sandbox.ExecRequest{
		Command: "python3 -c 'print(6 * 7)'",
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(result.ExitCode, result.Stdout)
}
```

`Client` implements `sandbox.Backend`, so an application can swap the HTTP
client for an in-process executor without changing its call sites.

## Identity

A workspace request includes an identity and an optional namespace.

| Form | Constructor | Headers sent |
| --- | --- | --- |
| Single identity | `sandbox.NewIdentity("user-42")` | `X-Runbox-Identity` |
| Tenant + user | `sandbox.ScopedIdentity("team-a", "user-42")` | `X-Runbox-Namespace` + `X-Runbox-Identity` |

Bind one identity at construction and override it per call:

```go
client, _ := sandbox.NewClient(sandbox.ClientOptions{BaseURL: url, Token: token})

// per-call identity, same client, safe for concurrent use
result, err := client.Exec(ctx, sandbox.NewIdentity("alice"), "ls -la", 30*time.Second)
```

## Run a command

With the bound identity:

```go
result, err := client.Run(ctx, sandbox.ExecRequest{
	Command: "python3 analyze.py files/input.csv",
	Timeout: 60 * time.Second,
	Files: []sandbox.FileUpload{
		{Path: "files/input.csv", Reader: f},        // streamed from any io.Reader
	},
})
```

The caller sets each attachment's relative path in `FileUpload.Path`. `Result` carries
`ExitCode`, `Stdout`, `Files` and `DurationMS`; the raw response is in
`docs/api.md` if you need the untruncated stream.

## Agent operations

Use a client bound to one identity with a matching runner release. The example fits inside the quick start's `main` function.

```go
ctx := context.Background()
if err := client.WriteText(ctx, "hello.py", "print(42)\n"); err != nil {
    panic(err)
}
job, err := client.StartJob(ctx, sandbox.Command{Command: "python3 hello.py"})
if err != nil {
    panic(err)
}
for offset := int64(0); ; {
    page, err := client.JobOutput(ctx, job.ID, offset, 0, 10000)
    if err != nil {
        panic(err)
    }
    fmt.Print(page.Output)
    if page.Done {
        break
    }
    offset = page.NextOffset
}
session, err := client.ConnectMCP(ctx)
if err != nil {
    panic(err)
}
defer session.Close()
tools, err := session.ListTools(ctx, nil)
if err != nil {
    panic(err)
}
fmt.Println(len(tools.Tools))
```

Use `client.Run` for standard commands such as `rg -n -- print hello.py`.
See [protocols and methods](../../docs/agent-api.md) and the
[Go streaming and terminal examples](../../internal/server/operations_test.go).

## Files

Uploads return the workspace path; there are no file IDs to translate.

```go
uploaded, err := client.UploadBytes(ctx, "input.csv", data) // or Upload / UploadFile / UploadBatch
```

Download a file to a writer, or to a path:

```go
name, n, err := client.DownloadPathTo(ctx, identity, "out/report.csv", w)
_, err = client.DownloadToFile(ctx, identity, "out/report.csv", "report.csv")
```

## Streaming and forwarding

`OpenPath` returns the body without buffering it. `OpenPathWithOptions` also
returns the headers, so an HTTP handler can forward status, length, type and
filename instead of guessing:

```go
reader, meta, err := client.OpenPathWithOptions(ctx, identity, "out/report.pdf",
	sandbox.PathOptions{Range: "bytes=0-1023"})
if err != nil {
	return err
}
defer reader.Close()
// meta.Name, meta.Size (-1 if unknown), meta.ContentType
```

A handler that proxies the download without touching disk:

```go
func forward(w http.ResponseWriter, r *http.Request, client *sandbox.Client, id sandbox.Identity) {
	reader, meta, err := client.OpenPathWithOptions(r.Context(), id, r.URL.Query().Get("path"),
		sandbox.PathOptions{Range: r.Header.Get("Range")})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer reader.Close()

	if meta.ContentType != "" {
		w.Header().Set("Content-Type", meta.ContentType)
	}
	if meta.Size >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(meta.Size, 10))
	}
	if meta.Name != "" {
		w.Header().Set("Content-Disposition", `attachment; filename="`+meta.Name+`"`)
	}
	if r.Header.Get("Range") != "" {
		w.WriteHeader(http.StatusPartialContent)
	}
	io.Copy(w, reader)
}
```

Directories and several paths at once come back as one tar stream:

```go
archive, err := client.OpenArchive(ctx, identity, []string{"out", "tmp/step2"})
defer archive.Close()
io.Copy(w, archive)
```

Both streams stop as soon as the client disconnects: the handler's writer
returns an error and `io.Copy` gives up, so no goroutine is left reading.

## Workspace helpers

```go
entries, err := client.List(ctx, identity, "out")
err = client.DeleteWorkspace(ctx, identity)   // identity and UID mapping survive
body, err := client.ReadPath(ctx, identity, "out/notes.txt") // small files only
```

## Health, limits and errors

```go
health, _ := client.Health(ctx)               // no identity required
caps, _ := client.Capabilities(ctx)           // limits and detected tools
ready, _ := client.IsReady(ctx)
err = client.WaitReady(ctx, time.Second)
metrics, _ := client.Metrics(ctx)
```

Failures come back as `*sandbox.Error` with `Status`, `Code` and `Message`:

```go
var apiErr *sandbox.Error
if errors.As(err, &apiErr) {
	switch apiErr.Code {
	case "busy", "quota_exceeded": // retry later, or clean the workspace
	case "timeout":                // raise ExecRequest.Timeout
	}
}
```

## Stop a job across Workers

Use the Controller's management origin and a separate token with `monitor.read`
and `tasks.stop` for the target namespace. The example assumes `jobID` is
the job ID returned by the execution client for a job you intend to stop.
The management reference also includes the Worker and identity hash. Pass the
reference from the task list unchanged. On a standalone server the task ID
already matches the execution job ID.

```go
func stopClusterJob(ctx context.Context, jobID string) error {
    admin, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{
        BaseURL: os.Getenv("RUNBOX_ADMIN_URL"),
        Token:   os.Getenv("RUNBOX_ADMIN_TOKEN"),
    })
    if err != nil { return err }
    ns := "acme"
    tasks, err := admin.ListTasks(ctx, &ns)
    if err != nil { return err }
    for _, task := range tasks {
        if task.JobID == jobID && task.Status == "running" {
            _, err = admin.StopTask(ctx, task.ID)
            return err
        }
    }
    return nil
}
```

When a Worker does not report, the task and namespace list methods signal
`partial_result`. The overview and paginated identity responses include a
partial flag. After an interrupted stop request, check the job status before
deciding whether to retry. Fetch job output directly from the execution client.

## Links

- API reference: [docs/api.md](../../docs/api.md)
- Deployment and hardening: [docs/deployment.md](../../docs/deployment.md)
- Changelog: [CHANGELOG.md](../../CHANGELOG.md)

### Resource policies

Use the management client with `policies.write` to set a per-identity upload limit
for the `acme` namespace. In a cluster, the response describes the saved policy.
Check the affected Workers for pending and failed policies before relying on it.

```go
target := sandbox.PolicyTarget{Namespace: "acme"}
limit := int64(4 << 20)
view, err := admin.UpdatePolicy(ctx, target, sandbox.PolicyPatch{"max_upload_bytes": &limit})
if err != nil { return err }
fmt.Println(view.Effective["max_upload_bytes"], view.Sources["max_upload_bytes"])
// To restore inheritance, pass sandbox.PolicyPatch{"max_upload_bytes": nil}.
```

## Browser uploads

On the trusted backend, use `Client` for sandbox operations and `AdminClient` for management. With a business client named `sandbox`, issue one signed URL using `link, err := sandbox.Presign(ctx, runbox.TransferRequest{Method: "PUT", Path: "in/report.pdf", MaxBytes: 5242880, Origin: "https://app.example"})` (using the `runbox` import alias). Return only the URL to the browser. Keep business and Worker credentials private. Send raw bytes with `Content-Type: application/octet-stream`. [View the request flow](https://runbox.xyun.dev/en/guide/transfers).
