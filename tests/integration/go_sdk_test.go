//go:build integration

package integration_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// test_sdks.py supplies both localhost addresses from the same disposable image.
func TestLiveSDK(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	admin, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{BaseURL: os.Getenv("RUNBOX_ADMIN_URL"), Token: os.Getenv("RUNBOX_ADMIN_TOKEN")})
	if err != nil {
		t.Fatal(err)
	}
	group := admin.Group("default")
	shared := group.Shared()
	if err := shared.EnsureDir(ctx, "library/go"); err != nil {
		t.Fatal(err)
	}
	if err := shared.WriteText(ctx, "library/go/SKILL.md", "Go"); err != nil {
		t.Fatal(err)
	}
	if got, err := shared.ReadText(ctx, "library/go/SKILL.md"); err != nil || got != "Go" {
		t.Fatal(got, err)
	}
	if err := group.EnsureMount(ctx, sandbox.Mount{Source: "library", Target: "skills", Mode: sandbox.MountChildren}); err != nil {
		t.Fatal(err)
	}
	if rules, err := group.ListMounts(ctx); err != nil || len(rules) != 1 || !rules[0].ReadOnly {
		t.Fatal(rules, err)
	}
	if err := group.DeleteMount(ctx, "skills"); err != nil {
		t.Fatal(err)
	}
	if err := shared.Remove(ctx, "library"); err != nil {
		t.Fatal(err)
	}
	if spec, err := admin.OpenAPI(ctx); err != nil || !strings.Contains(string(spec), "openapi") {
		t.Fatal("openapi", err)
	}
	if preview, err := admin.PreviewCleanup(ctx, 600); err != nil || preview.Eligible != 0 {
		t.Fatal("preview", err)
	}
	queue := 2
	view, err := admin.UpdateSettings(ctx, map[string]*int{"max_queue": &queue})
	if err != nil || view.Effective.MaxQueue != 2 {
		t.Fatal("queue update failed", err)
	}
	if v, err := admin.GetSettings(ctx); err != nil || v.Effective.MaxQueue != 2 {
		t.Fatal("settings read failed", err)
	}
	issued, err := admin.CreateToken(ctx, sandbox.TokenGrant{Purpose: "business", Permissions: []string{"execute", "files.read", "files.write"}, Namespaces: []string{"sdk"}})
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := admin.RotateToken(ctx, issued.ID)
	if err != nil || rotated.Token == issued.Token {
		t.Fatal("rotation failed", err)
	}
	data, err := sandbox.NewClient(sandbox.ClientOptions{BaseURL: os.Getenv("RUNBOX_URL"), Token: rotated.Token, Identity: sandbox.ScopedIdentity("sdk", "go")})
	if err != nil {
		t.Fatal(err)
	}
	shell, err := data.CreateSession(ctx, sandbox.SessionOptions{Runtime: "shell"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = data.ExecSession(ctx, shell.ID, sandbox.SessionCode{Code: "n=42"}); err != nil {
		t.Fatal(err)
	}
	if out, err := data.ExecSession(ctx, shell.ID, sandbox.SessionCode{Code: "echo $n"}); err != nil || out.Stdout != "42\n" {
		t.Fatal("shell state", err)
	}
	if _, err = data.CloseSession(ctx, shell.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = data.Upload(ctx, "目录/输入 file", strings.NewReader("go"), 2); err != nil {
		t.Fatal(err)
	}
	page, err := data.ReadText(ctx, "目录/输入 file", sandbox.TextRange{})
	if err != nil || page.Content != "go" {
		t.Fatal("read failed", err)
	}
	transfer, err := data.CreateTransfer(ctx, sandbox.TransferRequest{Method: "GET", Path: "目录/输入 file", MaxBytes: 2})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", os.Getenv("RUNBOX_URL")+"/v1/path?path="+url.QueryEscape(transfer.Path), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+transfer.Token)
	downloadResponse, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := io.ReadAll(downloadResponse.Body)
	downloadResponse.Body.Close()
	if err != nil || downloadResponse.StatusCode != 200 || string(payload) != "go" {
		t.Fatal("transfer failed", downloadResponse.StatusCode, err)
	}
	signed, err := data.Presign(ctx, sandbox.TransferRequest{Method: "GET", Path: "目录/输入 file", MaxBytes: 2})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(signed)
	if err != nil {
		t.Fatal(err)
	}
	signedData, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || string(signedData) != "go" {
		t.Fatal("presigned download failed")
	}
	plain, err := data.Run(ctx, sandbox.ExecRequest{Command: "echo check > out/probe", SkipOutputs: true})
	if err != nil || plain.ExitCode != 0 || len(plain.Files) != 0 {
		t.Fatal("skip_outputs failed", err)
	}
	var output string
	result, err := data.Stream(ctx, sandbox.Command{Command: "cat '目录/输入 file'"}, func(e sandbox.Event) error {
		if e.Type == "stdout" {
			output += e.Data
		}
		return nil
	})
	if err != nil || result.ExitCode != 0 || output != "go" {
		t.Fatal("stream failed", err)
	}
	job, err := data.StartJob(ctx, sandbox.Command{Command: "sleep 8"})
	if err != nil {
		t.Fatal(err)
	}
	ns := "sdk"
	if view, err := admin.Overview(ctx, &ns); err != nil || view.RunningJobs != 1 || view.Node != nil {
		t.Fatal("bad scoped overview", err)
	}
	if tasks, err := admin.ListTasks(ctx, &ns); err != nil || len(tasks) != 1 || tasks[0].ID != job.ID {
		t.Fatal("task list failed", err)
	}
	if page, err := admin.ListIdentities(ctx, sandbox.IdentityQuery{Namespace: &ns}); err != nil || len(page.Identities) != 1 {
		t.Fatal("identity page failed", err)
	} else {
		dir, err := admin.BrowseWorkspace(ctx, page.Identities[0].IdentityHash, sandbox.DirectoryQuery{Namespace: &ns, Path: "目录"})
		if err != nil || len(dir.Entries) == 0 {
			t.Fatal("cannot browse workspace", err)
		}
		key := page.Identities[0].IdentityHash
		result, err := admin.ManageWorkspaceFiles(ctx, key, sandbox.FileOperation{Action: "create", Paths: []string{"new.txt"}})
		if err != nil || len(result) != 1 || result[0].Error != "" {
			t.Fatal("file operation", err, result)
		}
		if err := admin.UploadWorkspaceFile(ctx, key, "go.bin", strings.NewReader("\x00\xff"), 2); err != nil {
			t.Fatal("upload failed", err)
		}
		body, err := admin.DownloadWorkspaceFile(ctx, key, "go.bin")
		if err != nil {
			t.Fatal("download failed", err)
		}
		raw, err := io.ReadAll(body)
		body.Close()
		if err != nil || string(raw) != "\x00\xff" {
			t.Fatal("download failed", err)
		}
		q := sandbox.WorkspaceTextQuery{Namespace: &ns, Path: "目录/输入 file"}
		if content, err := admin.ReadWorkspaceText(ctx, key, q); err != nil || content != "go" {
			t.Fatal("cannot read file", err)
		}
		if err := admin.WriteWorkspaceText(ctx, key, q, "go"); err != nil {
			t.Fatal("cannot save file", err)
		}
	}
	if history, err := admin.Insights(ctx, sandbox.InsightsQuery{Namespace: &ns, Window: "24h"}); err != nil || history.Workspaces != 1 || len(history.Machines) != 0 || history.Completed == 0 {
		t.Fatal("bad execution history", err)
	}
	if stopped, err := admin.StopTask(ctx, job.ID); err != nil || stopped.Status != "canceled" {
		t.Fatal("job cancel failed", err)
	}
	term, err := data.OpenTerminal(ctx, sandbox.Event{Command: "exec /bin/sh -i", Cols: 80, Rows: 20})
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	if err := term.Send(ctx, sandbox.Event{Type: "input", Data: "exit 7\n"}); err != nil {
		t.Fatal(err)
	}
	for {
		event, err := term.Receive(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if event.Type == "exit" {
			if event.Result == nil || event.Result.ExitCode != 7 {
				t.Fatal("unexpected terminal exit")
			}
			break
		}
	}
	session, err := data.ConnectMCP(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	response, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "read_file", Arguments: map[string]any{"path": "目录/输入 file"}})
	if err != nil || response.IsError {
		t.Fatal("MCP read failed", err)
	}
	if err := admin.RevokeToken(ctx, rotated.ID); err != nil {
		t.Fatal(err)
	}
	_, err = data.ReadText(ctx, "目录/输入 file", sandbox.TextRange{})
	var api *sandbox.Error
	if !errors.As(err, &api) || api.Status != 401 {
		t.Fatal("revoked token accepted", err)
	}
	rows, err := admin.ListTokens(ctx)
	if err != nil || len(rows) < 3 {
		t.Fatal("token listing failed", err)
	}
	events, err := admin.ListAudit(ctx)
	if err != nil || len(events) == 0 || events[0].Target != rotated.ID {
		t.Fatal("missing audit event", err)
	}
}
