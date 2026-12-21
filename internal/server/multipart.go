package server

import (
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/sdk/go"
)

// parseExecMultipart reads a multipart exec request without buffering file
// bodies in memory. Values are bounded per field; files stream into the
// identity workspace as they are read.
func (s *Server) parseExecMultipart(c *gin.Context, identity sandbox.Identity) (string, time.Duration, error) {
	reader, err := c.Request.MultipartReader()
	if err != nil {
		return "", 0, bodyError(err, "invalid multipart body")
	}
	var command string
	var timeout time.Duration
	// A duplicate scalar field is how a caller smuggles a second command past
	// a gateway that only inspects the first one; refuse it outright.
	seen := map[string]bool{}
	files := 0
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", 0, bodyError(err, "invalid multipart body")
		}
		name := part.FormName()
		filename := part.FileName()
		if filename == "" {
			value, valueErr := s.readPartValue(part, name)
			part.Close()
			if valueErr != nil {
				return "", 0, valueErr
			}
			switch name {
			case "command":
				if seen[name] {
					return "", 0, sandbox.BadRequest("duplicate command field")
				}
				seen[name] = true
				command = value
			case "timeout_seconds":
				if seen[name] {
					return "", 0, sandbox.BadRequest("duplicate timeout_seconds field")
				}
				seen[name] = true
				timeout = parseTimeoutSeconds(value)
			}
			continue
		}
		if name != "files" {
			_, _ = io.Copy(io.Discard, part)
			part.Close()
			continue
		}
		if files >= s.cfg.MaxAttachments {
			part.Close()
			return "", 0, sandbox.BadRequest(fmt.Sprintf("too many attachments (limit %d)", s.cfg.MaxAttachments))
		}
		files++
		_, saveErr := s.savePart(c, identity, part)
		if saveErr != nil {
			return "", 0, saveErr
		}
	}
	return command, timeout, nil
}

func (s *Server) readPartValue(part *multipart.Part, name string) (string, error) {
	limit := int64(4096)
	switch name {
	case "command":
		limit = s.cfg.MaxCommandBytes
		if limit <= 0 {
			limit = 64 << 10
		}
	case "timeout_seconds":
		limit = 32
	}
	data, err := io.ReadAll(io.LimitReader(part, limit+1))
	if err != nil {
		return "", bodyError(err, "cannot read multipart field")
	}
	if int64(len(data)) > limit {
		return "", sandbox.BadRequest(fmt.Sprintf("multipart field %q is too large", name))
	}
	return string(data), nil
}

// savePart is the common streaming path for uploads and execution attachments.
func (s *Server) savePart(c *gin.Context, id sandbox.Identity, part *multipart.Part) (sandbox.UploadedFile, error) {
	defer part.Close()
	filename := part.FileName()
	counting := &countingReader{reader: part}
	path, err := s.runner.SaveFile(c.Request.Context(), id, filename, counting, -1)
	s.metrics.uploadBytes.Add(counting.n)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return sandbox.UploadedFile{}, sandbox.TooLarge("request body is too large")
		}
		return sandbox.UploadedFile{}, err
	}
	return sandbox.UploadedFile{Path: path, Name: sandbox.SanitizeFileName(filename), Size: counting.n}, nil
}

func parseTimeoutSeconds(value string) time.Duration {
	if strings.TrimSpace(value) == "" {
		return 0
	}
	seconds, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || seconds <= 0 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}
