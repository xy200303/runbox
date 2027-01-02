package workspace

import (
	"bytes"
	"io"
	"unicode/utf8"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const blockSize = 32 << 10

// Keep only the requested page. The remainder still needs validation, and
// counting all lines makes continuation metadata independent of page size.
func streamPage(r io.Reader, q TextRange, limit int64) (TextPage, error) {
	var page TextPage
	if q.StartLine < 0 || q.EndLine < 0 || q.MaxBytes < utf8.UTFMax || q.Offset < 0 || (q.StartLine != 0 && q.Offset != 0) {
		return page, sandbox.BadRequest("invalid text range or UTF-8 offset")
	}
	buf := make([]byte, blockSize)
	var data []byte
	start, pos, lines, carry := -1, 0, 0, 0
	var last byte
	truncated := false
	for {
		n, err := io.ReadFull(r, buf[carry:])
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return TextPage{}, err
		}
		n += carry
		if int64(pos)+int64(n) > limit {
			return TextPage{}, sandbox.TooLarge("text exceeds the file limit; use GET /v1/path with Range")
		}
		if n == 0 {
			break
		}
		end := n
		// Retain a partial rune for the next block, never invalid bytes at EOF.
		if err == nil && buf[n-1] >= utf8.RuneSelf {
			i := n - 1
			for i > n-utf8.UTFMax && !utf8.RuneStart(buf[i]) {
				i--
			}
			if !utf8.FullRune(buf[i:n]) {
				end = i
			}
		}
		chunk := buf[:end]
		if !validText(chunk) {
			return TextPage{}, sandbox.UnsupportedMediaType("expected UTF-8 text without NUL bytes")
		}
		breaks := bytes.Count(chunk, []byte{'\n'})
		last = chunk[end-1]
		if start < 0 {
			if q.StartLine > 0 && q.StartLine <= lines+breaks+1 {
				start = pos + lineStart(chunk, q.StartLine-lines)
				page.StartLine = q.StartLine
			} else if q.StartLine == 0 && q.Offset <= pos+end {
				start = q.Offset
				if start < pos+end && !utf8.RuneStart(chunk[start-pos]) {
					return TextPage{}, sandbox.BadRequest("invalid text range or UTF-8 offset")
				}
				page.StartLine = lines + 1 + bytes.Count(chunk[:start-pos], []byte{'\n'})
			}
		}
		if start >= 0 && !truncated && (q.EndLine == 0 || q.EndLine > lines) {
			lo, hi := max(0, start-pos), end
			if q.EndLine > 0 && q.EndLine <= lines+breaks {
				hi = lineStart(chunk, q.EndLine-lines+1)
			}
			if lo < hi {
				count := min(q.MaxBytes-len(data), hi-lo)
				data = append(data, chunk[lo:lo+count]...)
				truncated = count < hi-lo
			}
		}
		lines += breaks
		pos += end
		carry = copy(buf, buf[end:n])
	}
	page.TotalLines = lines
	if pos > 0 && last != '\n' {
		page.TotalLines++
	}
	if q.StartLine > max(page.TotalLines, 1) {
		return TextPage{}, sandbox.BadRequest("start_line is past the end of the file")
	}
	if q.Offset > pos {
		return TextPage{}, sandbox.BadRequest("invalid text range or UTF-8 offset")
	}
	page.StartLine = max(1, page.StartLine)
	if q.EndLine > 0 && q.EndLine < page.StartLine {
		return TextPage{}, sandbox.BadRequest("end_line precedes the requested start")
	}
	if truncated {
		if i := bytes.LastIndexByte(data, '\n'); i >= 0 {
			data = data[:i+1]
		} else {
			for !utf8.Valid(data) {
				data = data[:len(data)-1]
			}
		}
		page.NextByte = start + len(data)
	}
	page.StartByte = max(0, start)
	page.Content = string(data)
	page.EndLine = page.StartLine + lineCount(data) - 1
	return page, nil
}
