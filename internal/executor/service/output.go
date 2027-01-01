package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/xy200303/runbox/internal/shared/workspace/fileops"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const defaultMaxOutputLogBytes = int64(200 << 20)

type outputOptions struct {
	MaxLines int
	MaxBytes int
	LogPath  string
}

func normalizeOutputOptions(maxLines, maxBytes int, logPath string) (outputOptions, bool, error) {
	if maxLines < 0 {
		return outputOptions{}, false, sandbox.BadRequest("invalid max_output_lines")
	}
	if maxBytes < 0 {
		return outputOptions{}, false, sandbox.BadRequest("invalid max_output_bytes")
	}
	if logPath != "" {
		if _, err := sandbox.NormalizeRel(logPath); err != nil {
			return outputOptions{}, false, sandbox.BadRequest("invalid output_log path")
		}
	}
	return outputOptions{MaxLines: maxLines, MaxBytes: maxBytes, LogPath: logPath},
		maxLines > 0 || maxBytes > 0 || logPath != "", nil
}

func effectiveInlineBytes(limit, requested int) int {
	if requested > 0 && requested < limit {
		limit = requested
	}
	if limit < 2 {
		limit = 2
	}
	return limit
}

// outputResult is the metadata and bounded preview produced by an output capture.
type outputResult struct {
	Preview         string
	LogPath         string
	OutputLines     int64
	OutputBytes     int64
	OutputTruncated bool
	LogTruncated    bool
}

type outputCapture struct {
	mu              sync.Mutex
	inlineBytes     int
	maxLines        int
	explicitPath    string
	prefix          string
	limitForwarding bool
	logLimit        int64
	stdoutInline    io.Writer
	stderrInline    io.Writer

	head       []byte
	tail       []byte
	tailPos    int
	tailCount  int
	totalBytes int64
	newlines   int64
	lastByte   byte

	pending       []byte
	file          *os.File
	tmpPath       string
	logPath       string
	fileBytes     int64
	logTruncated  bool
	logErr        error
	inlineStopped bool
}

func newOutputCapture(inlineBytes int, opts outputOptions, prefix string, limitForwarding bool, logLimit int64, stdout, stderr io.Writer) *outputCapture {
	if inlineBytes < 2 {
		inlineBytes = 2
	}
	if logLimit <= 0 {
		logLimit = defaultMaxOutputLogBytes
	}
	half := inlineBytes / 2
	return &outputCapture{
		inlineBytes:     inlineBytes,
		maxLines:        opts.MaxLines,
		explicitPath:    opts.LogPath,
		prefix:          prefix,
		limitForwarding: limitForwarding,
		logLimit:        logLimit,
		stdoutInline:    stdout,
		stderrInline:    stderr,
		head:            make([]byte, 0, half),
		tail:            make([]byte, inlineBytes-half),
	}
}

type outputWriter struct {
	capture *outputCapture
	kind    string
}

func (w outputWriter) Write(p []byte) (int, error) { return w.capture.write(w.kind, p) }

func (c *outputCapture) stdoutWriter() io.Writer { return outputWriter{capture: c, kind: "stdout"} }
func (c *outputCapture) stderrWriter() io.Writer { return outputWriter{capture: c, kind: "stderr"} }

func (c *outputCapture) inlineWriter(kind string) io.Writer {
	if kind == "stderr" {
		return c.stderrInline
	}
	return c.stdoutInline
}

func (c *outputCapture) lineCountLocked() int64 {
	return lineCount(c.totalBytes, c.newlines, c.lastByte)
}

func lineCount(total, newlines int64, last byte) int64 {
	if total > 0 && last != '\n' {
		return newlines + 1
	}
	return newlines
}

func (c *outputCapture) write(kind string, p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	bytesBefore, newlinesBefore, lastBefore := c.totalBytes, c.newlines, c.lastByte
	c.appendPreviewLocked(p)
	c.totalBytes += int64(len(p))
	c.newlines += int64(bytes.Count(p, []byte{'\n'}))
	c.lastByte = p[len(p)-1]

	if c.file != nil {
		if err := c.writeLogLocked(p); err != nil {
			c.logErr = err
			return 0, err
		}
	} else {
		c.pending = append(c.pending, p...)
		needLog := c.explicitPath != "" ||
			c.totalBytes > int64(c.inlineBytes) ||
			(c.maxLines > 0 && c.lineCountLocked() > int64(c.maxLines))
		if needLog {
			if err := c.startLogLocked(); err != nil {
				c.logErr = err
				return 0, err
			}
		}
	}

	if !c.limitForwarding {
		if w := c.inlineWriter(kind); w != nil {
			if _, err := w.Write(p); err != nil {
				return 0, err
			}
		}
		return len(p), nil
	}
	if c.inlineStopped {
		return len(p), nil
	}
	allowed := c.inlinePrefixLocked(bytesBefore, newlinesBefore, lastBefore, p)
	if allowed < len(p) {
		c.inlineStopped = true
	}
	if allowed > 0 {
		if w := c.inlineWriter(kind); w != nil {
			if _, err := w.Write(p[:allowed]); err != nil {
				return 0, err
			}
		}
	}
	return len(p), nil
}

func (c *outputCapture) inlinePrefixLocked(bytesBefore, newlinesBefore int64, lastBefore byte, p []byte) int {
	if bytesBefore > int64(c.inlineBytes) {
		return 0
	}
	if c.maxLines > 0 && lineCount(bytesBefore, newlinesBefore, lastBefore) > int64(c.maxLines) {
		return 0
	}
	limit := len(p)
	if remaining := c.inlineBytes - int(bytesBefore); remaining < limit {
		limit = remaining
	}
	if limit < 0 {
		return 0
	}
	if c.maxLines > 0 {
		total, newlines, last := bytesBefore, newlinesBefore, lastBefore
		for i := 0; i < limit; i++ {
			b := p[i]
			total++
			if b == '\n' {
				newlines++
			}
			last = b
			if lineCount(total, newlines, last) > int64(c.maxLines) {
				limit = i
				break
			}
		}
	}
	return limit
}

func (c *outputCapture) appendPreviewLocked(p []byte) {
	headLimit := c.inlineBytes / 2
	if len(c.head) < headLimit {
		take := headLimit - len(c.head)
		if take > len(p) {
			take = len(p)
		}
		c.head = append(c.head, p[:take]...)
		p = p[take:]
	}
	for len(p) > 0 {
		copied := copy(c.tail[c.tailPos:], p)
		c.tailPos = (c.tailPos + copied) % len(c.tail)
		p = p[copied:]
		if c.tailCount < len(c.tail) {
			c.tailCount += copied
			if c.tailCount > len(c.tail) {
				c.tailCount = len(c.tail)
			}
		}
	}
}

func (c *outputCapture) tailStringLocked() string {
	if c.tailCount < len(c.tail) {
		return string(c.tail[:c.tailCount])
	}
	ordered := append(append([]byte{}, c.tail[c.tailPos:]...), c.tail[:c.tailPos]...)
	return string(ordered)
}

func (c *outputCapture) startLogLocked() error {
	if c.file != nil {
		return nil
	}
	path := c.explicitPath
	if path == "" {
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return err
		}
		path = ".logs/" + c.prefix + "_" + hex.EncodeToString(nonce[:]) + ".log"
	}
	file, err := os.CreateTemp("", "runbox-output-*")
	if err != nil {
		return err
	}
	c.file = file
	c.tmpPath = file.Name()
	c.logPath = path
	if len(c.pending) > 0 {
		if err := c.writeLogLocked(c.pending); err != nil {
			_ = file.Close()
			_ = os.Remove(c.tmpPath)
			c.file = nil
			c.tmpPath = ""
			c.logPath = ""
			return err
		}
	}
	c.pending = nil
	return nil
}

func (c *outputCapture) writeLogLocked(p []byte) error {
	if c.file == nil {
		return nil
	}
	if c.logTruncated {
		return nil
	}
	remaining := c.logLimit - c.fileBytes
	if remaining <= 0 {
		if len(p) > 0 {
			c.logTruncated = true
		}
		return nil
	}
	if int64(len(p)) > remaining {
		p = p[:remaining]
		c.logTruncated = true
	}
	n, err := c.file.Write(p)
	c.fileBytes += int64(n)
	if err != nil {
		return err
	}
	return nil
}

func (c *outputCapture) previewLocked(truncated bool) string {
	head := string(c.head)
	tail := c.tailStringLocked()
	if !truncated {
		return head + tail
	}
	lines := c.lineCountLocked()
	if c.maxLines > 0 && lines > int64(c.maxLines) {
		headLines := c.maxLines / 5
		tailLines := c.maxLines - headLines
		if c.totalBytes <= int64(c.inlineBytes) {
			all := head + tail
			head = firstLines(all, headLines)
			tail = lastLines(all, tailLines)
		} else {
			head = firstLines(head, headLines)
			tail = lastLines(tail, tailLines)
		}
	}
	head = trimUTF8Head(head)
	tail = trimUTF8Tail(tail)
	omitted := c.totalBytes - int64(len(head)+len(tail))
	if omitted < 0 {
		omitted = 0
	}
	return fmt.Sprintf("%s\n…(%d bytes truncated)…\n%s", head, omitted, tail)
}

func countTextLines(s string) int64 {
	if s == "" {
		return 0
	}
	lines := int64(strings.Count(s, "\n"))
	if s[len(s)-1] != '\n' {
		lines++
	}
	return lines
}

func firstLines(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if countTextLines(s) <= int64(n) {
		return s
	}
	count := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			count++
			if count == n {
				return s[:i+1]
			}
		}
	}
	return s
}

func lastLines(s string, n int) string {
	if n <= 0 {
		return ""
	}
	lines := countTextLines(s)
	if lines <= int64(n) {
		return s
	}
	skip := lines - int64(n)
	var count int64
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			count++
			if count == skip {
				return s[i+1:]
			}
		}
	}
	return s
}

func trimUTF8Head(s string) string {
	for i := len(s) - 1; i >= 0 && i >= len(s)-utf8.UTFMax; i-- {
		if utf8.RuneStart(s[i]) {
			if !utf8.FullRuneInString(s[i:]) {
				return s[:i]
			}
			break
		}
	}
	return s
}

func trimUTF8Tail(s string) string {
	for len(s) > 0 && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return s
}

// finish stops capture, saves the log when requested or truncated and returns
// the bounded preview plus metadata. publish must commit the reader atomically.
func (c *outputCapture) finish(ctx context.Context, publish func(context.Context, string, io.Reader) error) (outputResult, error) {
	c.mu.Lock()
	lines := c.lineCountLocked()
	truncated := c.totalBytes > int64(c.inlineBytes) ||
		(c.maxLines > 0 && lines > int64(c.maxLines))
	info := outputResult{
		Preview:         c.previewLocked(truncated),
		OutputLines:     lines,
		OutputBytes:     c.totalBytes,
		OutputTruncated: truncated,
		LogTruncated:    c.logTruncated,
	}
	needLog := truncated || c.explicitPath != ""
	if needLog && c.file == nil && c.logErr == nil {
		c.logErr = c.startLogLocked()
	}
	logPath := c.logPath
	if c.file != nil {
		if err := c.file.Close(); err != nil && c.logErr == nil {
			c.logErr = err
		}
		c.file = nil
	}
	logErr := c.logErr
	tmpPath := c.tmpPath
	info.LogTruncated = c.logTruncated
	c.pending = nil
	c.mu.Unlock()

	cleanup := func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}
	if logErr != nil {
		cleanup()
		return info, logErr
	}
	if !needLog || logPath == "" || tmpPath == "" {
		cleanup()
		return info, nil
	}
	file, err := os.Open(tmpPath)
	if err != nil {
		cleanup()
		return info, err
	}
	err = publish(ctx, logPath, file)
	_ = file.Close()
	cleanup()
	if err != nil {
		return info, err
	}
	info.LogPath = logPath
	return info, nil
}

func (s *Service) maxLogBytes() int64 {
	if s.opts.MaxOutputBytes > 0 {
		return s.opts.MaxOutputBytes
	}
	return defaultMaxOutputLogBytes
}

func (s *Service) publishLog(ctx context.Context, dir string, uid int, rel string, reader io.Reader) error {
	_, err := s.files.Do(ctx, dir, uid, fileops.Request{
		Op:    fileops.Put,
		Path:  rel,
		Limit: s.maxLogBytes(),
	}, reader)
	return err
}

func (s *Service) finishOutputCapture(ctx context.Context, capture *outputCapture, dir string, uid int) (outputResult, error) {
	if capture == nil {
		return outputResult{}, nil
	}
	pubCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	return capture.finish(pubCtx, func(ctx context.Context, rel string, reader io.Reader) error {
		return s.publishLog(ctx, dir, uid, rel, reader)
	})
}

func withOutputResult(err error, info outputResult) error {
	if err == nil {
		return nil
	}
	var api *sandbox.Error
	if errors.As(err, &api) {
		copied := *api
		copied.LogPath = info.LogPath
		copied.OutputLines = info.OutputLines
		copied.OutputBytes = info.OutputBytes
		copied.OutputTruncated = info.OutputTruncated
		copied.LogTruncated = info.LogTruncated
		return &copied
	}
	return err
}
