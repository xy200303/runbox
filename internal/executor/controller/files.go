package controller

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/shared/httpx"
	"github.com/xy200303/runbox/internal/shared/workspace"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func (h *Handler) HandleReadText(c *gin.Context) {
	id, _, err := h.resolve(c)
	if err != nil {
		h.fail(c, err)
		return
	}
	if _, old := c.GetQuery("max_bytes"); old {
		h.fail(c, sandbox.BadRequest("max_bytes was removed; use max_lines or max_tokens"))
		return
	}
	var q sandbox.TextRange
	for key, dest := range map[string]*int{
		"start_line": &q.StartLine,
		"end_line":   &q.EndLine,
		"offset":     &q.Offset,
		"max_lines":  &q.MaxLines,
		"max_tokens": &q.MaxTokens,
	} {
		if value, ok := c.GetQuery(key); ok {
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 || (n == 0 && (key == "start_line" || key == "end_line")) {
				h.fail(c, sandbox.BadRequest("invalid "+key))
				return
			}
			*dest = n
		}
	}
	page, err := h.svc.ReadText(c.Request.Context(), id, c.Query("path"), q)
	if err != nil {
		h.fail(c, err)
		return
	}
	httpx.WriteJSON(c, http.StatusOK, page)
}

func (h *Handler) HandleChangeText(c *gin.Context) {
	id, _, err := h.resolve(c)
	if err != nil {
		h.fail(c, err)
		return
	}
	change, err := h.parseTextChange(c)
	if err != nil {
		h.fail(c, err)
		return
	}
	p := c.Query("path")
	created, err := h.svc.ChangeText(c.Request.Context(), id, p, change)
	if err != nil {
		h.fail(c, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(c, status, gin.H{"path": p})
}

func (h *Handler) parseTextChange(c *gin.Context) (workspace.TextChange, error) {
	var change workspace.TextChange
	patch := c.Request.Method == http.MethodPatch
	media, limit := "text/plain", min(h.cfg.MaxUploadBytes, int64(workspace.MaxTextBytes))
	if patch {
		media, limit = "application/json", min(h.cfg.MaxRequestBytes, int64(2*workspace.MaxTextBytes))
	}
	if c.ContentType() != media {
		return change, sandbox.UnsupportedMediaType("expected " + media)
	}
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, limit))
	if err != nil {
		return change, httpx.BodyError(err, "invalid text body")
	}
	if !utf8.Valid(raw) {
		return change, sandbox.UnsupportedMediaType("expected UTF-8")
	}
	if !patch {
		change.Content = raw
		return change, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	consume := func(expected json.Token) bool {
		tok, err := decoder.Token()
		return err == nil && tok == expected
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

func (h *Handler) HandleList(c *gin.Context) {
	id, _, err := h.resolve(c)
	if err != nil {
		h.fail(c, err)
		return
	}
	values, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil || len(values["path"]) > 1 {
		h.fail(c, sandbox.BadRequest("expected at most one directory path"))
		return
	}
	if len(values["path"]) == 1 {
		if _, err = sandbox.NormalizeRel(values.Get("path")); err != nil {
			h.fail(c, err)
			return
		}
	}
	entries, err := h.svc.List(c.Request.Context(), id, values.Get("path"))
	if err != nil {
		h.fail(c, err)
		return
	}
	if entries == nil {
		entries = []sandbox.ListEntry{}
	}
	httpx.WriteJSON(c, http.StatusOK, map[string]any{"entries": entries})
}

func (h *Handler) HandleDeletePath(c *gin.Context) {
	id, _, err := h.resolve(c)
	if err != nil {
		h.fail(c, err)
		return
	}
	if err := h.svc.Remove(c.Request.Context(), id, c.Query("path")); err != nil {
		h.fail(c, err)
		return
	}
	httpx.WriteJSON(c, http.StatusOK, map[string]bool{"deleted": true})
}
