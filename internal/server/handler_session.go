package server

import (
	"github.com/gin-gonic/gin"
	"github.com/xy200303/runbox/sdk/go"
	"net/http"
)

func (s *Server) handleSessions(c *gin.Context) {
	id, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	sid := c.Param("id")
	ctx := c.Request.Context()
	status := http.StatusOK
	var out any
	switch {
	case c.Request.Method == http.MethodPost && sid == "":
		var req sandbox.SessionOptions
		if err = s.readJSON(c, 4096, &req); err == nil {
			out, err = s.runner.CreateSession(ctx, id, req)
			status = http.StatusCreated
		}
	case c.Request.Method == http.MethodPost:
		var req sandbox.SessionCode
		if err = s.readJSON(c, 1<<20, &req); err == nil {
			out, err = s.runner.ExecSession(ctx, id, sid, req)
		}
	case c.Request.Method == http.MethodDelete:
		out, err = s.runner.CloseSession(ctx, id, sid)
	case sid != "":
		out, err = s.runner.Session(ctx, id, sid)
	default:
		var all []sandbox.Session
		all, err = s.runner.Sessions(ctx, id)
		out = gin.H{"sessions": all}
	}
	if err != nil {
		s.fail(c, err)
		return
	}
	writeJSON(c, status, out)
}
