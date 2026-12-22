package server

import (
	"net/http"
	"net/url"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/sdk/go"
)

// handleBatchDownload streams the requested workspace files as a tar archive.
// Paths are relative to the caller's workspace and may name files or
// directories.
func (s *Server) handleBatchDownload(c *gin.Context) {
	identity, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	values, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil || len(values["path"]) == 0 {
		s.fail(c, sandbox.BadRequest("expected archive paths"))
		return
	}
	for _, rel := range values["path"] {
		if _, err := sandbox.NormalizeRel(rel); err != nil {
			s.fail(c, err)
			return
		}
	}
	c.Header("Content-Type", "application/x-tar")
	c.Header("Content-Disposition", attachmentHeader("runbox-files.tar"))
	written, err := s.runner.Archive(c.Request.Context(), identity, values["path"], c.Writer)
	s.metrics.downloadBytes.Add(written)
	if err != nil {
		if c.Writer.Written() {
			panic(http.ErrAbortHandler)
		}
		c.Writer.Header().Del("Content-Disposition")
		c.Writer.Header().Del("Content-Type")
		s.fail(c, err)
	}
}
