// Package httpx provides shared Gin HTTP response, error, decoding, and download helpers.
package httpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/xy200303/runbox/internal/shared/protocol"
	"github.com/xy200303/runbox/internal/shared/workspace/fileops"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type drainingKey struct{}

// WithDrainSignal lets long-lived subscriptions end before HTTP shutdown
// waits for finite requests. It does not cancel ordinary request contexts.
func WithDrainSignal(ctx context.Context, done <-chan struct{}) context.Context {
	return context.WithValue(ctx, drainingKey{}, done)
}

// DrainSignal returns nil for servers without a shutdown signal.
func DrainSignal(ctx context.Context) <-chan struct{} {
	done, _ := ctx.Value(drainingKey{}).(<-chan struct{})
	return done
}

func WriteJSON(c *gin.Context, status int, body any) {
	c.JSON(status, body)
}

func RequestID(c *gin.Context) string {
	if id := c.Writer.Header().Get(protocol.HeaderRequestID); id != "" {
		return id
	}
	return c.GetHeader(protocol.HeaderRequestID)
}

func NewRequestID() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf[:])
}

// APIError maps err to the public error returned to clients.
func APIError(err error) *sandbox.Error {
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
	return apiErr
}

func Fail(c *gin.Context, log *slog.Logger, err error) {
	apiErr := APIError(err)
	if apiErr.Status >= 500 && log != nil {
		log.Error("request failed", "path", c.Request.URL.Path, "error", apiErr.Message)
	}
	if c.Writer.Written() {
		return
	}
	WriteJSON(c, apiErr.Status, apiErr)
}

func BodyError(err error, fallback string) error {
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return sandbox.TooLarge("request body is too large")
	}
	if errors.Is(err, http.ErrMissingFile) {
		return sandbox.BadRequest("missing file field")
	}
	return sandbox.BadRequest(fallback + ": " + err.Error())
}

func DecodeStrictJSON(c *gin.Context, maxBytes int64, dst any) error {
	if !strings.EqualFold(c.ContentType(), "application/json") {
		return sandbox.UnsupportedMediaType("application/json is required")
	}
	if maxBytes <= 0 {
		maxBytes = 1 << 20
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return BodyError(err, "invalid JSON request")
	}
	if dec.More() || dec.Decode(&struct{}{}) != io.EOF {
		return sandbox.BadRequest("invalid JSON request: unexpected trailing content")
	}
	return nil
}

func SinglePathQuery(c *gin.Context) {
	values := c.Request.URL.Query()
	if strings.Contains(c.Request.URL.RawQuery, ";") || len(values["path"]) != 1 {
		c.AbortWithStatusJSON(http.StatusBadRequest, sandbox.BadRequest("expected exactly one path"))
		return
	}
	if _, err := sandbox.NormalizeRel(values.Get("path")); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, err)
		return
	}
	c.Next()
}

func SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Cache-Control", "no-store")
		c.Next()
	}
}

func Recovery(log *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if recovered := recover(); recovered != nil {
				if recovered == http.ErrAbortHandler {
					panic(recovered)
				}
				if log != nil {
					log.Error("panic while handling request", "path", c.FullPath(), "panic", recovered)
				}
				if !c.Writer.Written() {
					Fail(c, log, sandbox.Internal("internal server error"))
				}
				c.Abort()
			}
		}()
		c.Next()
	}
}

func AccessLog(log *slog.Logger, observeStatus func(int)) gin.HandlerFunc {
	return func(c *gin.Context) {
		started := time.Now()
		reqID := NewRequestID()
		c.Header(protocol.HeaderRequestID, reqID)
		c.Next()

		status := c.Writer.Status()
		size := int64(c.Writer.Size())
		if size < 0 {
			size = 0
		}
		if observeStatus != nil {
			observeStatus(status)
		}
		if log != nil {
			log.Info("request",
				"request_id", reqID,
				"method", c.Request.Method,
				"path", c.FullPath(),
				"status", status,
				"bytes", size,
				"duration_ms", time.Since(started).Milliseconds(),
				"remote", c.Request.RemoteAddr,
			)
		}
	}
}

func RFC5987(value string) string {
	var builder strings.Builder
	for _, char := range []byte(value) {
		switch {
		case char >= 'a' && char <= 'z',
			char >= 'A' && char <= 'Z',
			char >= '0' && char <= '9',
			strings.ContainsRune("!#$&+-.^_`|~", rune(char)):
			builder.WriteByte(char)
		default:
			fmt.Fprintf(&builder, "%%%02X", char)
		}
	}
	return builder.String()
}

func AttachmentHeader(name string) string {
	fallback := strings.Map(func(char rune) rune {
		if char < 0x20 || char > 0x7e || char == '"' || char == '\\' {
			return '_'
		}
		return char
	}, name)
	if strings.TrimSpace(fallback) == "" {
		fallback = "file"
	}
	return fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s", fallback, RFC5987(name))
}

func ServeDownload(c *gin.Context, log *slog.Logger, name string, reader io.ReadCloser, addBytes func(int64)) {
	defer reader.Close()
	c.Header("Content-Type", "application/octet-stream")
	c.Header("Content-Disposition", AttachmentHeader(name))

	if file, ok := reader.(*fileops.Download); ok {
		http.ServeContent(c.Writer, c.Request, name, file.Modified, file)
		if size := c.Writer.Size(); size > 0 && addBytes != nil {
			addBytes(int64(size))
		}
		return
	}
	c.Status(http.StatusOK)
	written, err := io.Copy(c.Writer, reader)
	if err != nil && log != nil {
		log.Warn("stream interrupted", "path", c.Request.URL.Path, "error", err.Error())
	}
	if addBytes != nil {
		addBytes(written)
	}
}
