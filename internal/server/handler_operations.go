package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/sdk/go"
)

func (s *Server) readJSON(c *gin.Context, limit int64, dst any) error {
	if c.ContentType() != "application/json" {
		return sandbox.UnsupportedMediaType("expected application/json")
	}
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, min(s.cfg.MaxRequestBytes, limit)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return bodyError(err, "invalid JSON body")
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		if err == nil {
			return sandbox.BadRequest("expected one JSON value")
		}
		return bodyError(err, "invalid JSON body")
	}
	return nil
}

func (s *Server) handleJobs(c *gin.Context) {
	id, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	ctx := c.Request.Context()
	jobID := c.Param("id")
	status := http.StatusOK
	var result any
	switch {
	case c.Request.Method == http.MethodPost:
		var req sandbox.Command
		if err := s.readJSON(c, 1<<20, &req); err != nil {
			s.fail(c, err)
			return
		}
		result, err = s.runner.StartJob(ctx, id, req)
		status = http.StatusAccepted
	case c.Request.Method == http.MethodDelete:
		result, err = s.runner.StopJob(ctx, id, jobID)
	case jobID != "":
		result, err = s.runner.Job(ctx, id, jobID)
	default:
		var jobs []sandbox.Job
		jobs, err = s.runner.Jobs(ctx, id)
		result = gin.H{"jobs": jobs}
	}
	if err != nil {
		s.fail(c, err)
		return
	}
	writeJSON(c, status, result)
}

func (s *Server) handleJobOutput(c *gin.Context) {
	id, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	offset, e1 := strconv.ParseInt(c.DefaultQuery("offset", "0"), 10, 64)
	limit, e2 := strconv.Atoi(c.DefaultQuery("limit", "0"))
	wait, e3 := strconv.Atoi(c.DefaultQuery("wait_ms", "0"))
	if e1 != nil || e2 != nil || e3 != nil {
		s.fail(c, sandbox.BadRequest("expected integer offset, limit and wait_ms"))
		return
	}
	result, err := s.runner.JobOutput(c.Request.Context(), id, c.Param("id"), offset, limit, wait)
	if err != nil {
		s.fail(c, err)
		return
	}
	writeJSON(c, 200, result)
}

func (s *Server) handlePatch(c *gin.Context) {
	id, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	var req sandbox.PatchRequest
	if err := s.readJSON(c, 8<<20, &req); err != nil {
		s.fail(c, err)
		return
	}
	result, err := s.runner.ApplyPatch(c.Request.Context(), id, req)
	if err != nil {
		s.fail(c, err)
		return
	}
	writeJSON(c, 200, result)
}
