package server

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/sdk/go"
)

func (s *Server) handleList(c *gin.Context) {
	identity, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	entries, err := s.runner.List(c.Request.Context(), identity, c.Query("path"))
	if err != nil {
		s.fail(c, err)
		return
	}
	if entries == nil {
		entries = []sandbox.ListEntry{}
	}
	writeJSON(c, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleDeleteWorkspace(c *gin.Context) {
	identity, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	if err := s.runner.DeleteWorkspace(c.Request.Context(), identity); err != nil {
		s.fail(c, err)
		return
	}
	s.metrics.workspaceDeletes.Add(1)
	writeJSON(c, http.StatusOK, map[string]bool{"deleted": true})
}
