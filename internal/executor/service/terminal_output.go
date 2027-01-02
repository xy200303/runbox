package service

import (
	"io"
	"strings"
	"unicode/utf8"
)

// writeRing appends p to a circular buffer. total includes the bytes in p.
func writeRing(ring []byte, total int64, p []byte) {
	if len(ring) == 0 {
		return
	}
	if len(p) > len(ring) {
		p = p[len(p)-len(ring):]
	}
	start := int((total - int64(len(p))) % int64(len(ring)))
	n := copy(ring[start:], p)
	copy(ring, p[n:])
}

type terminalWindow struct {
	alwaysLog     bool
	logOnOverflow bool
}

func (w *terminalWindow) shouldLog(overflow bool) bool {
	return w.alwaysLog || (overflow && w.logOnOverflow)
}

func newTerminalCapture(limit int, opts outputOptions, logOnOverflow bool, logLimit int64, output io.Writer) *outputCapture {
	c := newOutputCapture(limit, opts, "terminal", false, logLimit, output, nil)
	c.terminal = &terminalWindow{alwaysLog: opts.LogPath != "" && !logOnOverflow, logOnOverflow: logOnOverflow}
	c.preview = make([]byte, 0, limit)
	return c
}

func (c *outputCapture) writeTerminalLocked(p []byte) (int, error) {
	// Before the first wrap, preview is the full transcript. Spool it only
	// when necessary. A short session can defer token counting until exit.
	if c.logErr == nil && c.terminal.shouldLog(c.totalBytes > int64(c.inlineBytes)) {
		if c.file == nil {
			c.logErr = c.startLogLocked()
		}
		if c.logErr == nil {
			c.logErr = c.writeLogLocked(p)
		}
	}
	c.preview = c.preview[:min(c.inlineBytes, len(c.preview)+len(p))]
	writeRing(c.preview, c.totalBytes, p)
	// A PTY must remain live even when writing the transcript failed. finish
	// reports any persistence error separately from the live stream.
	if c.stdoutInline != nil {
		return c.stdoutInline.Write(p)
	}
	return len(p), nil
}

func (c *outputCapture) terminalPreviewLocked() (string, bool, error) {
	b := c.preview
	wrapped := c.totalBytes > int64(len(b))
	if wrapped && len(b) > 0 {
		pos := int(c.totalBytes % int64(len(b)))
		b = append(append(make([]byte, 0, len(b)), b[pos:]...), b[:pos]...)
		for len(b) > 0 && !utf8.RuneStart(b[0]) {
			b = b[1:]
		}
	}
	raw := completePrefix(b)
	text := strings.ToValidUTF8(string(raw), "\uFFFD")
	tail, err := textSuffix(text, c.maxLines, c.maxTokens)
	return tail, wrapped || len(tail) < len(text) || len(raw) < len(b), err
}

// A trailing newline terminates the final line. It doesn't add an empty line.
func textSuffix(text string, lines, tokens int) (string, error) {
	if lines > 0 {
		end := len(strings.TrimSuffix(text, "\n"))
		for range lines {
			i := strings.LastIndexByte(text[:end], '\n')
			if i < 0 {
				end = -1
				break
			}
			end = i
		}
		text = text[end+1:]
	}
	if tokens == 0 || len(text) <= tokens {
		return text, nil
	}
	enc := outputCodec()
	_, parts, err := enc.Encode(text)
	if err != nil {
		return "", err
	}
	if len(parts) <= tokens {
		return text, nil
	}
	start := len(text)
	for _, p := range parts[len(parts)-tokens:] {
		start -= len(p)
	}
	for start < len(text) {
		if utf8.RuneStart(text[start]) {
			n, err := enc.Count(text[start:])
			if err != nil {
				return "", err
			}
			if n <= tokens {
				return text[start:], nil
			}
		}
		start++
	}
	return "", nil
}
