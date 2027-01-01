package controller

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/xy200303/runbox/internal/shared/caller"
	"github.com/xy200303/runbox/internal/shared/protocol"
	"github.com/xy200303/runbox/internal/shared/workspace"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type mcpCallerKey struct{}

type mcpCaller struct {
	identity sandbox.Identity
	perms    caller.Permissions
}

type fileArgs struct {
	Path string `json:"path"`
}
type readArgs struct {
	Path string `json:"path"`
	sandbox.TextRange
}
type writeArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}
type editArgs struct {
	Path  string         `json:"path"`
	Edits []sandbox.Edit `json:"edits"`
}
type sessionArgs struct {
	ID string `json:"id"`
}
type sessionExecArgs struct {
	ID string `json:"id"`
	sandbox.SessionCode
}
type jobArgs struct {
	ID string `json:"id"`
}
type logArgs struct {
	ID     string `json:"id"`
	Offset int64  `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	WaitMS int    `json:"wait_ms,omitempty"`
}

func addTool[I, O any](srv *mcp.Server, permission, name, description string, fn func(context.Context, sandbox.Identity, I) (O, error)) {
	mcp.AddTool(srv, &mcp.Tool{Name: name, Description: description}, func(ctx context.Context, _ *mcp.CallToolRequest, in I) (*mcp.CallToolResult, any, error) {
		who, ok := ctx.Value(mcpCallerKey{}).(mcpCaller)
		if !ok {
			return nil, nil, sandbox.Unauthorized("missing caller identity")
		}
		if !who.perms.Has(permission) {
			return nil, nil, sandbox.Forbidden("insufficient permissions")
		}
		out, err := fn(ctx, who.identity, in)
		if err != nil {
			var api *sandbox.Error
			if errors.As(err, &api) && api.Status < 500 {
				return nil, nil, errors.New(api.Code + ": " + api.Message)
			}
			return nil, nil, errors.New("runner operation failed")
		}
		return nil, out, nil
	})
}

func (h *Handler) MCPHandler() gin.HandlerFunc {
	srv := mcp.NewServer(&mcp.Implementation{Name: "runbox", Version: h.cfg.Version}, nil)
	r := h.svc
	addTool(srv, protocol.PermExecute, "execute_command", "Run a shell command in the workspace. Use rg or grep for content and rg --files or find for file names. Set skip_outputs for commands that need no artifact list. Set max_output_lines or max_output_bytes to bound inline output and save the full log; log_path is returned. Check exit_code.", func(ctx context.Context, id sandbox.Identity, in sandbox.Command) (*sandbox.Result, error) {
		return r.RunCommand(ctx, id, in, nil, nil)
	})
	addTool(srv, protocol.PermRead, "list_directory", "List a workspace directory. Omit path for the root.", func(ctx context.Context, id sandbox.Identity, in struct {
		Path string `json:"path,omitempty"`
	}) (gin.H, error) {
		entries, err := r.List(ctx, id, in.Path)
		return gin.H{"entries": entries}, err
	})
	addTool(srv, protocol.PermRead, "read_file", "Read UTF-8 text by inclusive 1-based lines or byte offset. Continue with next_byte as offset.", func(ctx context.Context, id sandbox.Identity, in readArgs) (workspace.TextPage, error) {
		q := workspace.TextRange(in.TextRange)
		if q.MaxBytes == 0 {
			q.MaxBytes = h.cfg.MaxStdoutBytes
		}
		q.MaxBytes = min(q.MaxBytes, h.cfg.MaxStdoutBytes)
		return r.ReadText(ctx, id, in.Path, q)
	})
	addTool(srv, protocol.PermWrite, "write_file", "Create or overwrite one UTF-8 file. Empty content clears it.", func(ctx context.Context, id sandbox.Identity, in writeArgs) (fileArgs, error) {
		_, err := r.ChangeText(ctx, id, in.Path, workspace.TextChange{Content: []byte(in.Content)})
		return fileArgs{in.Path}, err
	})
	addTool(srv, protocol.PermWrite, "edit_file", "Apply 1 to 64 unique, disjoint replacements to one file. Optional start_line disambiguates a match.", func(ctx context.Context, id sandbox.Identity, in editArgs) (fileArgs, error) {
		if len(in.Edits) < 1 || len(in.Edits) > workspace.MaxTextEdits {
			return fileArgs{}, sandbox.BadRequest("expected 1 to 64 edits")
		}
		edits := make([]workspace.TextEdit, len(in.Edits))
		for i, e := range in.Edits {
			edits[i] = workspace.TextEdit{StartLine: e.StartLine, OldText: e.OldText, NewText: &e.NewText}
		}
		_, err := r.ChangeText(ctx, id, in.Path, workspace.TextChange{Edits: edits})
		return fileArgs{in.Path}, err
	})
	addTool(srv, protocol.PermWrite, "apply_patch", "Apply a Git unified diff in the workspace. Set check=true for validation only.", r.ApplyPatch)
	addTool(srv, protocol.PermExecute, "create_session", "Start a stateful shell, python or node interpreter. Use exec_session for subsequent steps and close_session to release it.", r.CreateSession)
	addTool(srv, protocol.PermExecute, "list_sessions", "List live interpreters for this identity.", func(ctx context.Context, id sandbox.Identity, _ struct{}) (gin.H, error) {
		sessions, err := r.Sessions(ctx, id)
		return gin.H{"sessions": sessions}, err
	})
	addTool(srv, protocol.PermExecute, "get_session", "Read interpreter status and expiry.", func(ctx context.Context, id sandbox.Identity, in sessionArgs) (sandbox.Session, error) {
		return r.Session(ctx, id, in.ID)
	})
	addTool(srv, protocol.PermExecute, "exec_session", "Execute code in a live interpreter. Print the desired output. A timeout closes the session.", func(ctx context.Context, id sandbox.Identity, in sessionExecArgs) (sandbox.Result, error) {
		return r.ExecSession(ctx, id, in.ID, in.SessionCode)
	})
	addTool(srv, protocol.PermExecute, "close_session", "Stop the interpreter and release its resources.", func(ctx context.Context, id sandbox.Identity, in sessionArgs) (sandbox.Session, error) {
		return r.CloseSession(ctx, id, in.ID)
	})
	addTool(srv, protocol.PermExecute, "start_job", "Start a background shell command and return its ID immediately.", r.StartJob)
	addTool(srv, protocol.PermExecute, "list_jobs", "List current and recent jobs in this workspace.", func(ctx context.Context, id sandbox.Identity, _ struct{}) (gin.H, error) {
		jobs, err := r.Jobs(ctx, id)
		return gin.H{"jobs": jobs}, err
	})
	addTool(srv, protocol.PermExecute, "get_job", "Read job status and exit code.", func(ctx context.Context, id sandbox.Identity, in jobArgs) (sandbox.Job, error) {
		return r.Job(ctx, id, in.ID)
	})
	addTool(srv, protocol.PermExecute, "job_output", "Read incremental job output. Pass next_offset as offset. wait_ms can be up to 30000.", func(ctx context.Context, id sandbox.Identity, in logArgs) (sandbox.JobOutput, error) {
		return r.JobOutput(ctx, id, in.ID, in.Offset, in.Limit, in.WaitMS)
	})
	addTool(srv, protocol.PermExecute, "stop_job", "Cancel a running job.", func(ctx context.Context, id sandbox.Identity, in jobArgs) (sandbox.Job, error) {
		return r.StopJob(ctx, id, in.ID)
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{
		Stateless:             true,
		JSONResponse:          true,
		MaxRequestBodyBytes:   min(h.cfg.MaxRequestBytes, 8<<20),
		CrossOriginProtection: http.NewCrossOriginProtection(),
	})
	return func(c *gin.Context) {
		id, perms, err := h.resolve(c)
		if err != nil {
			h.fail(c, err)
			return
		}
		req := c.Request.WithContext(context.WithValue(c.Request.Context(), mcpCallerKey{}, mcpCaller{id, perms}))
		handler.ServeHTTP(c.Writer, req)
	}
}
