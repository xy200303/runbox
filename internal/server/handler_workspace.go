package server

import (
	"net/http"
	"net/url"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/sdk/go"
)

func (s *Server) handleList(c *gin.Context) {
	identity, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	values, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil || len(values["path"]) > 1 {
		s.fail(c, sandbox.BadRequest("expected at most one directory path"))
		return
	}
	if len(values["path"]) == 1 {
		if _, err = sandbox.NormalizeRel(values.Get("path")); err != nil {
			s.fail(c, err)
			return
		}
	}
	entries, err := s.runner.List(c.Request.Context(), identity, values.Get("path"))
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
	id, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	if s.pool != nil {
		if hostID, prepErr := s.runner.PrepareHostIdentity(c.Request.Context(), id, false); prepErr == nil {
			if evictErr := s.pool.EvictIdentity(c.Request.Context(), hostID.Key, hostID.UID, false); evictErr != nil {
				s.fail(c, evictErr)
				return
			}
		}
	}
	if err := s.runner.DeleteWorkspace(c.Request.Context(), id); err != nil {
		s.fail(c, err)
		return
	}
	s.metrics.workspaceDeletes.Add(1)
	writeJSON(c, http.StatusOK, map[string]bool{"deleted": true})
}
