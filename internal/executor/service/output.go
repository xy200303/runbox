package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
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
	MaxLines  int
	MaxTokens int
	LogPath   string
}

func normalizeOutputOptions(maxLines, maxTokens int, logPath string) (outputOptions, bool, error) {
	if maxLines < 0 {
		return outputOptions{}, false, sandbox.BadRequest("invalid max_output_lines")
	}
	if maxTokens < 0 {
		return outputOptions{}, false, sandbox.BadRequest("invalid max_output_tokens")
	}
	if logPath != "" {
		if _, err := sandbox.NormalizeRel(logPath); err != nil {
			return outputOptions{}, false, sandbox.BadRequest("invalid output_log path")
		}
	}
	return outputOptions{MaxLines: maxLines, MaxTokens: maxTokens, LogPath: logPath},
		maxLines > 0 || maxTokens > 0 || logPath != "", nil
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

func (info outputResult) apply(result *sandbox.Result, stream bool) {
	if !stream {
		result.Stdout = info.Preview
	} else {
		result.Stdout = ""
		if info.OutputTruncated {
			result.OutputPreview = info.Preview
		}
	}
	result.LogPath = info.LogPath
	result.OutputLines = info.OutputLines
	result.OutputBytes = info.OutputBytes
	result.OutputTruncated = info.OutputTruncated
	result.LogTruncated = info.LogTruncated
}

type outputCapture struct {
	mu              sync.Mutex
	finished        bool
	inlineBytes     int
	maxLines        int
	maxTokens       int
	explicitPath    string
	prefix          string
	terminal        *terminalWindow
	limitForwarding bool
	logLimit        int64
	stdoutInline    io.Writer
	stderrInline    io.Writer

	preview    []byte
	forwarded  int
	totalBytes int64
	newlines   int64
	lastByte   byte

	file          *os.File
	tmpPath       string
	logPath       string
	fileBytes     int64
	logTruncated  bool
	logErr        error
	inlineStopped bool
}

func newOutputCapture(inlineBytes int, opts outputOptions, prefix string, limitForwarding bool, logLimit int64, stdout, stderr io.Writer) *outputCapture {
	if logLimit <= 0 {
		logLimit = defaultMaxOutputLogBytes
	}
	return &outputCapture{
		inlineBytes:     inlineBytes,
		maxLines:        opts.MaxLines,
		maxTokens:       opts.MaxTokens,
		explicitPath:    opts.LogPath,
		prefix:          prefix,
		limitForwarding: limitForwarding,
		logLimit:        logLimit,
		stdoutInline:    stdout,
		stderrInline:    stderr,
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

	if c.finished {
		return 0, io.ErrClosedPipe
	}
	c.totalBytes += int64(len(p))
	c.newlines += int64(bytes.Count(p, []byte{'\n'}))
	c.lastByte = p[len(p)-1]
	if c.terminal != nil {
		return c.writeTerminalLocked(p)
	}
	// Keep one bounded prefix. Until we spill it also serves as the start
	// of the log, so small outputs need neither a temp file nor a second copy.
	if c.file == nil && (c.explicitPath != "" || c.inlineStopped || len(p) > c.inlineBytes-len(c.preview)) {
		if err := c.startLogLocked(); err != nil {
			c.logErr = err
			return 0, err
		}
	}
	if err := c.writeLogLocked(p); err != nil {
		c.logErr = err
		return 0, err
	}
	if c.inlineStopped {
		return len(p), nil
	}
	room := c.inlineBytes - len(c.preview)
	c.preview = append(c.preview, p[:min(room, len(p))]...)
	if !c.limitForwarding || (c.maxLines == 0 && c.maxTokens == 0) {
		if w := c.inlineWriter(kind); w != nil {
			if _, err := w.Write(p); err != nil {
				return 0, err
			}
		}
		return len(p), nil
	}
	// Do not charge each Write independently. A token or a Chinese character
	// can span multiple writes, even on a single output stream.
	text := completePrefix(c.preview)
	// A PTY may emit arbitrary bytes. Never feed malformed data to the
	// tokenizer or exceed the budget by expanding it to replacement runes.
	// Keep the original bytes in the log.
	if rest := text[c.forwarded:]; !utf8.Valid(rest) {
		pos := c.forwarded
		for pos < len(text) {
			r, n := utf8.DecodeRune(text[pos:])
			if r == utf8.RuneError && n == 1 {
				break
			}
			pos += n
		}
		text = text[:pos]
		c.inlineStopped = true
	}
	end := len(text)
	if (c.maxLines > 0 && c.lineCountLocked() > int64(c.maxLines)) || (c.maxTokens > 0 && end > c.maxTokens) {
		prefix, err := textPrefix(string(text), c.maxLines, c.maxTokens)
		if err != nil {
			return 0, err
		}
		end = len(prefix)
	}
	if end < len(text) || len(p) > room {
		c.inlineStopped = true
	}
	if end > c.forwarded {
		if w := c.inlineWriter(kind); w != nil {
			if _, err := w.Write(text[c.forwarded:end]); err != nil {
				return 0, err
			}
		}
		c.forwarded = end
	}
	return len(p), nil
}

// Defer only an incomplete trailing rune. The raw log always keeps every byte.
func completePrefix(b []byte) []byte {
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				return b[:i]
			}
			break
		}
	}
	return b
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
	if len(c.preview) > 0 {
		if err := c.writeLogLocked(c.preview); err != nil {
			_ = file.Close()
			_ = os.Remove(c.tmpPath)
			c.file = nil
			c.tmpPath = ""
			c.logPath = ""
			return err
		}
	}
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

// finish stops capture, saves the log when requested or truncated and returns
// the bounded preview plus metadata. publish must commit the reader atomically.
func (c *outputCapture) finish(ctx context.Context, publish func(context.Context, string, io.Reader) error) (outputResult, error) {
	c.mu.Lock()
	c.finished = true
	lines := c.lineCountLocked()
	var preview string
	var previewErr error
	var truncated bool
	if c.terminal != nil {
		preview, truncated, previewErr = c.terminalPreviewLocked()
	} else if c.limitForwarding {
		// Reuse the exact text already delivered. Later writes can change
		// the tokenizer's last merge but cannot retract a streamed event.
		if c.maxTokens > 0 || c.maxLines > 0 {
			preview = strings.ToValidUTF8(string(c.preview[:c.forwarded]), "\uFFFD")
			truncated = int64(c.forwarded) < c.totalBytes
		}
	} else {
		raw := completePrefix(c.preview)
		valid := strings.ToValidUTF8(string(raw), "\uFFFD")
		preview, previewErr = textPrefix(valid, c.maxLines, c.maxTokens)
		truncated = int64(len(raw)) < c.totalBytes || len(preview) < len(valid)
	}
	info := outputResult{
		Preview:         preview,
		OutputLines:     lines,
		OutputBytes:     c.totalBytes,
		OutputTruncated: truncated,
		LogTruncated:    c.logTruncated,
	}
	needLog := truncated || c.explicitPath != ""
	if c.terminal != nil {
		needLog = c.terminal.shouldLog(truncated)
	}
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
	c.mu.Unlock()

	cleanup := func() {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}
	if logErr == nil {
		logErr = previewErr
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
