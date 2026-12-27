package controller

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/xy200303/runbox/internal/daemon/middleware"
	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	"github.com/xy200303/runbox/internal/daemon/module/policy/contract"
	transfercontract "github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	"github.com/xy200303/runbox/internal/shared/httpx"
	"github.com/xy200303/runbox/internal/shared/workspace"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// Monitoring alone must never grant visibility into filenames.
func (h *Handler) browse(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	actor := middleware.Caller(c)
	if !actor.IsSuperadmin() && !actor.Has(authcontract.Read) {
		httpx.Fail(c, h.log, sandbox.Forbidden("file read permission required"))
		return
	}
	write := c.Request.Method != http.MethodGet
	var grant *transfercontract.AdminTransfer
	path := c.Query("path")
	if c.FullPath() == "/admin/v1/identities/:hash/transfers" {
		var input sandbox.WorkspaceTransferRequest
		if err := httpx.DecodeStrictJSON(c, 64<<10, &input); err != nil {
			httpx.Fail(c, h.log, err)
			return
		}
		if input.Method != http.MethodGet && input.Method != http.MethodPut {
			httpx.Fail(c, h.log, sandbox.BadRequest("expected GET or PUT"))
			return
		}
		path = input.Path
		write = input.Method == http.MethodPut
		grant = &transfercontract.AdminTransfer{Method: input.Method, ParentID: actor.ID, ExpiresAt: actor.ExpiresAt, Endpoint: "/admin"}
		// Navigational downloads have no Origin. Bind browser PUT to the
		// authenticated Admin origin, never an arbitrary value supplied in JSON.
		if write && c.GetHeader("Origin") != "" {
			if !middleware.AdminOrigin(c.Request, h.cfg.TLSCert) {
				httpx.Fail(c, h.log, sandbox.Forbidden("invalid Admin origin"))
				return
			}
			grant.Origin = c.GetHeader("Origin")
		}
	}
	actions := []string{authcontract.ActRead}
	if write {
		if !actor.IsSuperadmin() && !actor.Has(authcontract.Write) {
			httpx.Fail(c, h.log, sandbox.Forbidden("file write permission required"))
			return
		}
		actions = append(actions, authcontract.ActWrite)
	}
	f, ok := h.parseMonitorFilter(c, authcontract.ObjFiles, actions...)
	if !ok {
		return
	}
	key := c.Param("hash")
	offset, err := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if !sandbox.ValidKey(key) || err != nil || offset < 0 || offset > 10000000 || len(path) > 4096 {
		httpx.Fail(c, h.log, sandbox.BadRequest("invalid workspace, path or offset"))
		return
	}
	req := transfercontract.AdminFileRequest{Key: key, Path: path, Offset: offset, Text: c.FullPath() == "/admin/v1/identities/:hash/text"}
	req.Transfer = grant
	if grant != nil || req.Text || path != "" {
		if _, err = sandbox.NormalizeRel(path); err != nil {
			httpx.Fail(c, h.log, err)
			return
		}
	}
	if grant == nil && c.Request.Method == http.MethodPost {
		var op sandbox.FileOperation
		if err := httpx.DecodeStrictJSON(c, 2<<20, &op); err != nil {
			httpx.Fail(c, h.log, err)
			return
		}
		if err := workspace.ValidateOperation(op); err != nil {
			httpx.Fail(c, h.log, err)
			return
		}
		req.Operation = &op
	} else if grant == nil && write {
		var input struct {
			Content *string `json:"content"`
		}
		if err := httpx.DecodeStrictJSON(c, 6*transfercontract.MaxEditorBytes+1024, &input); err != nil {
			httpx.Fail(c, h.log, err)
			return
		}
		if input.Content == nil {
			httpx.Fail(c, h.log, sandbox.BadRequest("content is required"))
			return
		}
		if len(*input.Content) > transfercontract.MaxEditorBytes {
			httpx.Fail(c, h.log, sandbox.TooLarge("file exceeds the editor limit"))
			return
		}
		data := []byte(*input.Content)
		req.Content = &data
	}
	ctx := c.Request.Context()
	var result transfercontract.AdminFileResult
	if h.cluster != nil {
		result, err = h.cluster.AdminFile(ctx, f.scope(), req, actor.ID, httpx.RequestID(c))
	} else {
		row, e := h.identities.GetIdentity(ctx, key)
		if e != nil && !errors.Is(e, authcontract.ErrIdentityNotFound) {
			httpx.Fail(c, h.log, unavailable())
			return
		}
		ns := ""
		if row.Namespace != nil {
			ns = *row.Namespace
		}
		if e != nil || !f.allows(row.Group, ns) {
			httpx.Fail(c, h.log, sandbox.NotFound("workspace not found"))
			return
		}
		ev := contract.AuditEvent{Actor: actor.ID, RequestID: httpx.RequestID(c), Action: req.Action(), Target: key, Group: row.Group}
		if ns != "" {
			ev.Namespaces = []string{ns}
		}
		if err = h.svc.RecordAudit(ctx, ev); err == nil {
			result, err = h.host.AdminFile(ctx, req)
		}
	}
	if err != nil {
		httpx.Fail(c, h.log, err)
		return
	}
	switch {
	case req.Operation != nil:
		httpx.WriteJSON(c, http.StatusOK, sandbox.FileResults{Results: result.Outcomes})
	case grant != nil:
		if result.Transfer == nil {
			httpx.Fail(c, h.log, unavailable())
			return
		}
		httpx.WriteJSON(c, http.StatusCreated, result.Transfer)
	case write:
		c.Status(http.StatusNoContent)
	case req.Text:
		httpx.WriteJSON(c, http.StatusOK, sandbox.WorkspaceText{Content: string(result.Content)})
	default:
		httpx.WriteJSON(c, http.StatusOK, result.Directory)
	}
}
