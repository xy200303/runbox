package server

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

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

	var payload sandbox.Command
	mediaType, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
	switch mediaType {
	case "multipart/form-data":
		_, payload, err = s.receiveMultipart(c, identity, true)
		if err != nil {
			s.failExec(c, err)
			return
		}
	case "application/json", "":
		decoder := json.NewDecoder(c.Request.Body)
		if decodeErr := decoder.Decode(&payload); decodeErr != nil && !errors.Is(decodeErr, io.EOF) {
			s.failExec(c, bodyError(decodeErr, "invalid JSON body"))
			return
		}
	default:
		s.failExec(c, sandbox.UnsupportedMediaType("Content-Type must be application/json or multipart/form-data"))
		return
	}

	result, err := s.runner.RunCommand(c.Request.Context(), identity, payload, nil, nil)
	if err != nil {
		s.failExec(c, err)
		return
	}
	writeJSON(c, http.StatusOK, result)
}
