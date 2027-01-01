package controller

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/executor/proc"
	"github.com/xy200303/runbox/internal/shared/httpx"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type countingReader struct {
	reader io.Reader
	n      int64
}

func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.n += int64(n)
	return n, err
}

func (h *Handler) HandleExec(c *gin.Context) {
	id, _, err := h.resolve(c)
	if err != nil {
		h.fail(c, err)
		return
	}
	if h.hooks.OnExecStart != nil {
		h.hooks.OnExecStart()
	}
	if h.hooks.OnExecEnd != nil {
		defer h.hooks.OnExecEnd()
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, h.cfg.MaxRequestBytes)

	var payload sandbox.Command
	mediaType, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
	switch mediaType {
	case "multipart/form-data":
		_, payload, err = h.ReceiveMultipart(c, id, true)
		if err != nil {
			h.failExec(c, err)
			return
		}
	case "application/json", "":
		decoder := json.NewDecoder(c.Request.Body)
		if decodeErr := decoder.Decode(&payload); decodeErr != nil && !errors.Is(decodeErr, io.EOF) {
			h.failExec(c, httpx.BodyError(decodeErr, "invalid JSON body"))
			return
		}
	default:
		h.failExec(c, sandbox.UnsupportedMediaType("Content-Type must be application/json or multipart/form-data"))
		return
	}

	long := startLongResponse(c)
	result, err := h.svc.RunCommand(c.Request.Context(), id, payload, nil, nil)
	long.finish(http.StatusOK, result, err, h.failExec)
}

func (h *Handler) WriteUpload(c *gin.Context, id sandbox.Identity, rel string, body io.Reader, size int64) (sandbox.UploadedFile, bool, error) {
	counting := &countingReader{reader: body}
	created, err := h.svc.WritePath(c.Request.Context(), id, rel, counting, size)
	if h.hooks.OnUploadBytes != nil {
		h.hooks.OnUploadBytes(counting.n)
	}
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		err = sandbox.TooLarge("request body is too large")
	}
	return sandbox.UploadedFile{Path: rel, Name: path.Base(rel), Size: counting.n}, created, err
}

func (h *Handler) ReceiveMultipart(c *gin.Context, id sandbox.Identity, execMode bool) (files []sandbox.UploadedFile, cmd sandbox.Command, err error) {
	reader, e := c.Request.MultipartReader()
	if e != nil {
		return nil, cmd, httpx.BodyError(e, "invalid multipart body")
	}
	limit := h.cfg.MaxBatchFiles
	if execMode {
		limit = h.cfg.MaxAttachments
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
			return files, cmd, httpx.BodyError(nextErr, "invalid multipart body")
		}
		field := part.FormName()
		if field == "files" {
			if len(files) >= len(manifest) || part.FileName() == "" {
				return files, cmd, sandbox.BadRequest("unexpected file or missing manifest")
			}
			file, _, saveErr := h.WriteUpload(c, id, manifest[len(files)].Path, part, -1)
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
		value, readErr := h.readPartValue(part, field)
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
		case execMode && field == "command":
			cmd.Command = value
		case execMode && field == "timeout_seconds":
			seconds, parseErr := strconv.Atoi(strings.TrimSpace(value))
			if parseErr != nil || seconds < 0 {
				return files, cmd, sandbox.BadRequest("invalid timeout_seconds")
			}
			cmd.TimeoutSeconds = seconds
		case execMode && field == "max_output_lines":
			lines, parseErr := strconv.Atoi(strings.TrimSpace(value))
			if parseErr != nil || lines < 0 {
				return files, cmd, sandbox.BadRequest("invalid max_output_lines")
			}
			cmd.MaxOutputLines = lines
		case execMode && field == "max_output_bytes":
			size, parseErr := strconv.Atoi(strings.TrimSpace(value))
			if parseErr != nil || size < 0 {
				return files, cmd, sandbox.BadRequest("invalid max_output_bytes")
			}
			cmd.MaxOutputBytes = size
		case execMode && field == "output_log":
			cmd.OutputLog = value
		case execMode && field == "skip_outputs":
			if value != "true" && value != "false" {
				return files, cmd, sandbox.BadRequest("invalid skip_outputs")
			}
			cmd.SkipOutputs = value == "true"
		case execMode && field == "secrets":
			if !utf8.ValidString(value) || json.Unmarshal([]byte(value), &cmd.Secrets) != nil {
				return files, cmd, sandbox.BadRequest("invalid secrets JSON")
			}
		default:
			return files, cmd, sandbox.BadRequest("unexpected multipart field")
		}
	}
	if len(files) != len(manifest) || (!execMode && len(files) == 0) {
		return files, cmd, sandbox.BadRequest("manifest and file count differ")
	}
	return files, cmd, nil
}

func (h *Handler) readPartValue(part *multipart.Part, name string) (string, error) {
	limit := int64(4096)
	switch name {
	case "manifest":
		limit = 1 << 20
	case "secrets":
		limit = 64 << 10
	case "command":
		limit = h.cfg.MaxCommandBytes
		if limit <= 0 {
			limit = 64 << 10
		}
	case "timeout_seconds":
		limit = 32
	}
	data, err := io.ReadAll(io.LimitReader(part, limit+1))
	if err != nil {
		return "", httpx.BodyError(err, "cannot read multipart field")
	}
	if int64(len(data)) > limit {
		return "", sandbox.BadRequest(fmt.Sprintf("multipart field %q is too large", name))
	}
	return string(data), nil
}

type eventWriter struct {
	kind string
	send func(sandbox.Event) error
	tail []byte
}

func (w *eventWriter) Write(p []byte) (int, error) {
	n := len(p)
	if len(w.tail) > 0 {
		p = append(w.tail, p...)
		w.tail = nil
	}
	for i := max(0, len(p)-3); i < len(p); i++ {
		if utf8.RuneStart(p[i]) && !utf8.FullRune(p[i:]) {
			w.tail = append([]byte{}, p[i:]...)
			p = p[:i]
			break
		}
	}
	if len(p) > 0 {
		if err := w.send(sandbox.Event{Type: w.kind, Data: string(p)}); err != nil {
			return 0, err
		}
	}
	return n, nil
}

func eventError(err error) sandbox.Event {
	var api *sandbox.Error
	if !errors.As(err, &api) {
		api = sandbox.Internal("execution failed")
	}
	return sandbox.Event{Type: "error", Error: api}
}

func (h *Handler) HandleStream(c *gin.Context) {
	id, _, err := h.resolve(c)
	if err != nil {
		h.fail(c, err)
		return
	}
	var req sandbox.Command
	if err := h.readJSON(c, 1<<20, &req); err != nil {
		h.fail(c, err)
		return
	}
	if req.TimeoutSeconds < 0 {
		h.fail(c, sandbox.BadRequest("invalid timeout_seconds"))
		return
	}
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	stream := openEventStream(c, cancel)
	defer stream.close()
	res, err := h.svc.RunCommand(ctx, id, req, &eventWriter{kind: "stdout", send: stream.send}, &eventWriter{kind: "stderr", send: stream.send})
	if err != nil {
		stream.finish(eventError(err))
		return
	}
	res.Stdout = ""
	stream.finish(sandbox.Event{Type: "exit", Result: res})
}

type upgradeWriter struct{ gin.ResponseWriter }

func (w upgradeWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	raw := w.ResponseWriter.(interface{ Unwrap() http.ResponseWriter }).Unwrap()
	return http.NewResponseController(raw).Hijack()
}

func (h *Handler) HandleTerminal(c *gin.Context) {
	id, _, err := h.resolve(c)
	if err != nil {
		h.fail(c, err)
		return
	}
	conn, err := websocket.Accept(upgradeWriter{c.Writer}, c.Request, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(128 << 10)
	ctx, cancel := context.WithCancel(c.Request.Context())
	defer cancel()
	var writeMu sync.Mutex
	send := func(event sandbox.Event) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		write, stop := context.WithTimeout(ctx, terminalWriteTimeout)
		defer stop()
		err := wsjson.Write(write, conn, event)
		if err != nil {
			cancel()
		}
		return err
	}
	// Pings keep idle terminals open through proxies. The reader goroutine below answers pongs.
	go func() {
		ticker := time.NewTicker(keepAliveInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if conn.Ping(ctx) != nil {
					return
				}
			}
		}
	}()
	var start sandbox.Event
	opening, stop := context.WithTimeout(ctx, 10*time.Second)
	err = wsjson.Read(opening, conn, &start)
	stop()
	if err != nil || start.Type != "start" {
		_ = send(eventError(sandbox.BadRequest("expected start message")))
		return
	}
	input := make(chan proc.TerminalInput, 8)
	go func() {
		defer cancel()
		for {
			var msg sandbox.Event
			if wsjson.Read(ctx, conn, &msg) != nil {
				return
			}
			var in proc.TerminalInput
			switch msg.Type {
			case "input":
				in.Data = msg.Data
			case "interrupt":
				in.Data = "\x03"
			case "resize":
				if msg.Rows == 0 || msg.Cols == 0 {
					_ = send(eventError(sandbox.BadRequest("expected positive terminal dimensions")))
					return
				}
				in.Rows, in.Cols = msg.Rows, msg.Cols
			case "close":
				return
			default:
				_ = send(eventError(sandbox.BadRequest("unknown terminal message")))
				return
			}
			select {
			case input <- in:
			case <-ctx.Done():
				return
			}
		}
	}()
	ready := func() error { return send(sandbox.Event{Type: "ready"}) }
	code, err := h.svc.Terminal(ctx, id, start, input, ready, &eventWriter{kind: "output", send: send})
	if err != nil {
		_ = send(eventError(err))
		return
	}
	_ = send(sandbox.Event{Type: "exit", Result: &sandbox.Result{ExitCode: code, Files: []sandbox.Output{}}})
}

func (h *Handler) HandlePatch(c *gin.Context) {
	id, _, err := h.resolve(c)
	if err != nil {
		h.fail(c, err)
		return
	}
	var req sandbox.PatchRequest
	if err := h.readJSON(c, 8<<20, &req); err != nil {
		h.fail(c, err)
		return
	}
	result, err := h.svc.ApplyPatch(c.Request.Context(), id, req)
	if err != nil {
		h.fail(c, err)
		return
	}
	httpx.WriteJSON(c, http.StatusOK, result)
}
