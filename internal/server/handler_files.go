package server

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/sdk/go"
)

func singlePath(c *gin.Context) {
	values, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil || len(values["path"]) != 1 {
		c.AbortWithStatusJSON(400, sandbox.BadRequest("expected exactly one path"))
		return
	}
	if _, err := sandbox.NormalizeRel(values.Get("path")); err != nil {
		c.AbortWithStatusJSON(400, err)
		return
	}
	c.Next()
}

func (s *Server) handleUpload(c *gin.Context) {
	id, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	if typ, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type")); typ != "application/octet-stream" {
		s.fail(c, sandbox.UnsupportedMediaType("expected application/octet-stream"))
		return
	}
	data := http.MaxBytesReader(c.Writer, c.Request.Body, s.cfg.MaxRequestBytes)
	file, created, err := s.writeUpload(c, id, c.Query("path"), data, c.Request.ContentLength)
	if err != nil {
		s.fail(c, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(c, status, file)
}

func (s *Server) writeUpload(c *gin.Context, id sandbox.Identity, rel string, body io.Reader, size int64) (sandbox.UploadedFile, bool, error) {
	counting := &countingReader{reader: body}
	created, err := s.runner.WritePath(c.Request.Context(), id, rel, counting, size)
	s.metrics.uploadBytes.Add(counting.n)
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		err = sandbox.TooLarge("request body is too large")
	}
	return sandbox.UploadedFile{Path: rel, Name: path.Base(rel), Size: counting.n}, created, err
}

func (s *Server) handleUploadBatch(c *gin.Context) {
	id, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, s.cfg.MaxRequestBytes)
	files, _, err := s.receiveMultipart(c, id, false)
	if err != nil {
		s.fail(c, err)
		return
	}
	writeJSON(c, http.StatusOK, map[string]any{"files": files})
}

func (s *Server) handlePath(c *gin.Context) {
	identity, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	path := c.Query("path")
	reader, name, err := s.runner.OpenPath(c.Request.Context(), identity, path)
	if err != nil {
		s.fail(c, err)
		return
	}
	s.serveDownload(c, name, reader)
}

func (s *Server) handleDeletePath(c *gin.Context) {
	identity, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	path := c.Query("path")
	if err := s.runner.Remove(c.Request.Context(), identity, path); err != nil {
		s.fail(c, err)
		return
	}
	writeJSON(c, http.StatusOK, map[string]bool{"deleted": true})
}
