package server

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/sdk/go"
)

func (s *Server) handleExec(c *gin.Context) {
	identity, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	s.metrics.execTotal.Add(1)
	s.metrics.activeExecs.Add(1)
	defer s.metrics.activeExecs.Add(-1)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, s.cfg.MaxRequestBytes)

	var command string
	var timeout time.Duration
	mediaType, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
	switch mediaType {
	case "multipart/form-data":
		command, timeout, err = s.parseExecMultipart(c, identity)
		if err != nil {
			s.failExec(c, err)
			return
		}
	case "application/json", "":
		var payload struct {
			Command        string `json:"command"`
			TimeoutSeconds int    `json:"timeout_seconds"`
		}
		decoder := json.NewDecoder(c.Request.Body)
		if decodeErr := decoder.Decode(&payload); decodeErr != nil && !errors.Is(decodeErr, io.EOF) {
			s.failExec(c, bodyError(decodeErr, "invalid JSON body"))
			return
		}
		command = payload.Command
		if payload.TimeoutSeconds > 0 {
			timeout = time.Duration(payload.TimeoutSeconds) * time.Second
		}
	default:
		s.failExec(c, sandbox.UnsupportedMediaType("Content-Type must be application/json or multipart/form-data"))
		return
	}

	result, err := s.runner.Exec(c.Request.Context(), identity, command, timeout)
	if err != nil {
		s.failExec(c, err)
		return
	}
	writeJSON(c, http.StatusOK, result)
}
