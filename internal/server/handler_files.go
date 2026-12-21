package server

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/sdk/go"
)

func (s *Server) handleUpload(c *gin.Context) {
	identity, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, s.cfg.MaxRequestBytes)
	reader, err := c.Request.MultipartReader()
	if err != nil {
		s.fail(c, bodyError(err, "invalid multipart body"))
		return
	}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			s.fail(c, bodyError(err, "invalid multipart body"))
			return
		}
		name := part.FormName()
		filename := part.FileName()
		if filename != "" && name == "files" {
			part.Close()
			s.fail(c, sandbox.BadRequest("use /v1/files/batch for multiple files"))
			return
		}
		if filename == "" || name != "file" {
			_, _ = io.Copy(io.Discard, part)
			part.Close()
			continue
		}
		file, saveErr := s.savePart(c, identity, part)
		if saveErr != nil {
			s.fail(c, saveErr)
			return
		}
		writeJSON(c, http.StatusOK, file)
		return
	}
	s.fail(c, sandbox.BadRequest("missing file field"))
}

func (s *Server) handleUploadBatch(c *gin.Context) {
	identity, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, s.cfg.MaxRequestBytes)
	reader, err := c.Request.MultipartReader()
	if err != nil {
		s.fail(c, bodyError(err, "invalid multipart body"))
		return
	}
	files := make([]sandbox.UploadedFile, 0)
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			s.fail(c, bodyError(err, "invalid multipart body"))
			return
		}
		name := part.FormName()
		filename := part.FileName()
		if filename == "" || name != "files" {
			_, _ = io.Copy(io.Discard, part)
			part.Close()
			continue
		}
		if len(files) >= s.cfg.MaxBatchFiles {
			part.Close()
			s.fail(c, sandbox.BadRequest(fmt.Sprintf("batch exceeds %d files", s.cfg.MaxBatchFiles)))
			return
		}
		file, saveErr := s.savePart(c, identity, part)
		if saveErr != nil {
			s.fail(c, saveErr)
			return
		}
		files = append(files, file)
	}
	if len(files) == 0 {
		s.fail(c, sandbox.BadRequest("missing files field"))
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
	if strings.TrimSpace(path) == "" {
		s.fail(c, sandbox.BadRequest("path query parameter is required"))
		return
	}
	reader, name, err := s.runner.OpenPath(c.Request.Context(), identity, path)
	if err != nil {
		s.fail(c, err)
		return
	}
	s.serveDownload(c, name, reader)
}

// handleDeletePath removes one workspace path. A workspace over its quota
// cannot run a cleanup command, so this is the way back under the limit.
func (s *Server) handleDeletePath(c *gin.Context) {
	identity, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	path := c.Query("path")
	if strings.TrimSpace(path) == "" {
		s.fail(c, sandbox.BadRequest("path query parameter is required"))
		return
	}
	if err := s.runner.Remove(c.Request.Context(), identity, path); err != nil {
		s.fail(c, err)
		return
	}
	writeJSON(c, http.StatusOK, map[string]bool{"deleted": true})
}
