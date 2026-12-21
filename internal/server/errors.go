package server

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/sdk/go"
)

func (s *Server) failExec(c *gin.Context, err error) {
	reason := "other"
	var apiErr *sandbox.Error
	if errors.As(err, &apiErr) {
		switch apiErr.Code {
		case "timeout":
			reason = "timeout"
		case "busy":
			reason = "busy"
		}
	}
	s.metrics.observeExecError(reason)
	s.fail(c, err)
}

func (s *Server) fail(c *gin.Context, err error) {
	apiErr := &sandbox.Error{Status: http.StatusInternalServerError, Code: "internal", Message: "internal server error"}
	var typed *sandbox.Error
	if errors.As(err, &typed) {
		copied := *typed
		apiErr = &copied
	}
	if apiErr.Status == 0 {
		apiErr.Status = http.StatusInternalServerError
	}
	if apiErr.Message == "" {
		apiErr.Message = http.StatusText(apiErr.Status)
	}
	if apiErr.Status >= 500 {
		s.log.Error("request failed", "path", c.Request.URL.Path, "error", apiErr.Message)
	}
	if c.Writer.Written() {
		return
	}
	writeJSON(c, apiErr.Status, apiErr)
}

func bodyError(err error, fallback string) error {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return sandbox.TooLarge("request body is too large")
	}
	if errors.Is(err, http.ErrMissingFile) {
		return sandbox.BadRequest("missing file field")
	}
	return sandbox.BadRequest(fallback + ": " + err.Error())
}
