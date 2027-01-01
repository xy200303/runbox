package controller

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/shared/httpx"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func (h *Handler) HandleSessions(c *gin.Context) {
	id, _, err := h.resolve(c)
	if err != nil {
		h.fail(c, err)
		return
	}
	sid := c.Param("id")
	ctx := c.Request.Context()
	status := http.StatusOK
	var out any
	switch {
	case c.Request.Method == http.MethodPost && sid == "":
		var req sandbox.SessionOptions
		if err = h.readJSON(c, 4096, &req); err == nil {
			out, err = h.svc.CreateSession(ctx, id, req)
			status = http.StatusCreated
		}
	case c.Request.Method == http.MethodPost:
		var req sandbox.SessionCode
		if err = h.readJSON(c, 1<<20, &req); err == nil {
			long := startLongResponse(c)
			result, runErr := h.svc.ExecSession(ctx, id, sid, req)
			long.finish(http.StatusOK, result, runErr, h.fail)
			return
		}
	case c.Request.Method == http.MethodDelete:
		out, err = h.svc.CloseSession(ctx, id, sid)
	case sid != "":
		out, err = h.svc.Session(ctx, id, sid)
	default:
		var all []sandbox.Session
		all, err = h.svc.Sessions(ctx, id)
		out = gin.H{"sessions": all}
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	httpx.WriteJSON(c, status, out)
}

func (h *Handler) HandleJobs(c *gin.Context) {
	id, _, err := h.resolve(c)
	if err != nil {
		h.fail(c, err)
		return
	}
	ctx := c.Request.Context()
	jobID := c.Param("id")
	status := http.StatusOK
	var result any
	switch {
	case c.Request.Method == http.MethodPost:
		var req sandbox.Command
		if err := h.readJSON(c, 1<<20, &req); err != nil {
			h.fail(c, err)
			return
		}
		result, err = h.svc.StartJob(ctx, id, req)
		status = http.StatusAccepted
	case c.Request.Method == http.MethodDelete:
		result, err = h.svc.StopJob(ctx, id, jobID)
	case jobID != "":
		result, err = h.svc.Job(ctx, id, jobID)
	default:
		var jobs []sandbox.Job
		jobs, err = h.svc.Jobs(ctx, id)
		result = gin.H{"jobs": jobs}
	}
	if err != nil {
		h.fail(c, err)
		return
	}
	httpx.WriteJSON(c, status, result)
}

func (h *Handler) HandleJobOutput(c *gin.Context) {
	id, _, err := h.resolve(c)
	if err != nil {
		h.fail(c, err)
		return
	}
	offset, e1 := strconv.ParseInt(c.DefaultQuery("offset", "0"), 10, 64)
	limit, e2 := strconv.Atoi(c.DefaultQuery("limit", "0"))
	wait, e3 := strconv.Atoi(c.DefaultQuery("wait_ms", "0"))
	if e1 != nil || e2 != nil || e3 != nil {
		h.fail(c, sandbox.BadRequest("expected integer offset, limit and wait_ms"))
		return
	}
	result, err := h.svc.JobOutput(c.Request.Context(), id, c.Param("id"), offset, limit, wait)
	if err != nil {
		h.fail(c, err)
		return
	}
	httpx.WriteJSON(c, http.StatusOK, result)
}
