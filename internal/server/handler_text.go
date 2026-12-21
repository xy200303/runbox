package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/workspace"
	"github.com/xy200303/runbox/sdk/go"
)

func (s *Server) handleReadText(c *gin.Context) {
	id, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	q := workspace.TextRange{MaxBytes: s.cfg.MaxStdoutBytes}
	for key, dest := range map[string]*int{
		"start_line": &q.StartLine, "end_line": &q.EndLine,
		"offset": &q.Offset, "max_bytes": &q.MaxBytes,
	} {
		if value, ok := c.GetQuery(key); ok {
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 || (n == 0 && key != "offset") {
				s.fail(c, sandbox.BadRequest("invalid "+key))
				return
			}
			*dest = n
		}
	}
	q.MaxBytes = min(q.MaxBytes, s.cfg.MaxStdoutBytes)
	page, err := s.runner.ReadText(c.Request.Context(), id, c.Query("path"), q)
	if err != nil {
		s.fail(c, err)
		return
	}
	writeJSON(c, http.StatusOK, page)
}

func (s *Server) handleChangeText(c *gin.Context) {
	id, err := s.identity(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	change, err := s.parseTextChange(c)
	if err != nil {
		s.fail(c, err)
		return
	}
	path := c.Query("path")
	created, err := s.runner.ChangeText(c.Request.Context(), id, path, change)
	if err != nil {
		s.fail(c, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(c, status, gin.H{"path": path})
}

func (s *Server) parseTextChange(c *gin.Context) (workspace.TextChange, error) {
	var change workspace.TextChange
	patch := c.Request.Method == http.MethodPatch
	media, limit := "text/plain", min(s.cfg.MaxUploadBytes, int64(workspace.MaxTextBytes))
	if patch {
		media, limit = "application/json", min(s.cfg.MaxRequestBytes, int64(2*workspace.MaxTextBytes))
	}
	if c.ContentType() != media {
		return change, sandbox.UnsupportedMediaType("expected " + media)
	}
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, limit))
	if err != nil {
		return change, bodyError(err, "invalid text body")
	}
	if !utf8.Valid(raw) {
		return change, sandbox.UnsupportedMediaType("expected UTF-8")
	}
	if !patch {
		change.Content = raw
		return change, nil
	}
	// Decode one entry at a time. A small JSON body can contain a very
	// large number of empty objects when decoded into an unbounded slice.
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	consume := func(expected json.Token) bool {
		token, err := decoder.Token()
		return err == nil && token == expected
	}
	if !consume(json.Delim('{')) || !consume("edits") || !consume(json.Delim('[')) {
		return change, sandbox.BadRequest("expected a JSON object with a nonempty edits array")
	}
	for decoder.More() {
		var edit workspace.TextEdit
		if len(change.Edits) >= workspace.MaxTextEdits || decoder.Decode(&edit) != nil {
			return change, sandbox.BadRequest("expected at most 64 edits with old_text, new_text and optional start_line")
		}
		change.Edits = append(change.Edits, edit)
	}
	if len(change.Edits) == 0 || !consume(json.Delim(']')) || !consume(json.Delim('}')) || decoder.Decode(new(json.RawMessage)) != io.EOF {
		return change, sandbox.BadRequest("expected only a nonempty edits array")
	}
	return change, nil
}
