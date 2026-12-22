package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/sdk/go"
)

// receiveMultipart validates the entire manifest before opening the first file.
// Only manifest paths select the destination. MIME filenames are informational.
func (s *Server) receiveMultipart(c *gin.Context, id sandbox.Identity, exec bool) (files []sandbox.UploadedFile, cmd sandbox.Command, err error) {
	reader, e := c.Request.MultipartReader()
	if e != nil {
		return nil, cmd, bodyError(e, "invalid multipart body")
	}
	limit := s.cfg.MaxBatchFiles
	if exec {
		limit = s.cfg.MaxAttachments
	}
	var manifest []struct {
		Path string `json:"path"`
	}
	seen := map[string]bool{}
	defer func() {
		if err == nil || len(files) == 0 {
			return
		}
		var typed *sandbox.Error
		if !errors.As(err, &typed) {
			typed = sandbox.Internal("upload failed")
		}
		partial := *typed
		index := len(files)
		partial.Completed = files
		partial.FailedIndex = &index
		err = &partial
	}()
	for {
		part, nextErr := reader.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return files, cmd, bodyError(nextErr, "invalid multipart body")
		}
		field := part.FormName()
		if field == "files" {
			if len(files) >= len(manifest) || part.FileName() == "" {
				return files, cmd, sandbox.BadRequest("unexpected file or missing manifest")
			}
			file, _, saveErr := s.writeUpload(c, id, manifest[len(files)].Path, part, -1)
			if saveErr != nil {
				return files, cmd, saveErr
			}
			files = append(files, file)
			continue
		}
		if seen[field] || len(files) != 0 || part.FileName() != "" {
			return files, cmd, sandbox.BadRequest("duplicate or misplaced multipart field")
		}
		seen[field] = true
		value, readErr := s.readPartValue(part, field)
		if readErr != nil {
			return files, cmd, readErr
		}
		switch {
		case field == "manifest":
			if !utf8.ValidString(value) || json.Unmarshal([]byte(value), &manifest) != nil || len(manifest) == 0 || len(manifest) > limit {
				return files, cmd, sandbox.BadRequest("invalid manifest or file count")
			}
			paths := make(map[string]bool, len(manifest))
			for _, item := range manifest {
				if _, e := sandbox.NormalizeRel(item.Path); e != nil {
					return files, cmd, e
				}
				if paths[item.Path] {
					return files, cmd, sandbox.BadRequest("duplicate upload path")
				}
				paths[item.Path] = true
			}
		case exec && field == "command":
			cmd.Command = value
		case exec && field == "timeout_seconds":
			seconds, parseErr := strconv.Atoi(strings.TrimSpace(value))
			if parseErr != nil || seconds < 0 {
				return files, cmd, sandbox.BadRequest("invalid timeout_seconds")
			}
			cmd.TimeoutSeconds = seconds
		case exec && field == "skip_outputs":
			if value != "true" && value != "false" {
				return files, cmd, sandbox.BadRequest("invalid skip_outputs")
			}
			cmd.SkipOutputs = value == "true"
		default:
			return files, cmd, sandbox.BadRequest("unexpected multipart field")
		}
	}
	if len(files) != len(manifest) || (!exec && len(files) == 0) {
		return files, cmd, sandbox.BadRequest("manifest and file count differ")
	}
	return files, cmd, nil
}

func (s *Server) readPartValue(part *multipart.Part, name string) (string, error) {
	limit := int64(4096)
	switch name {
	case "manifest":
		limit = 1 << 20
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
