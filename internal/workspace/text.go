package workspace

import (
	"bytes"
	"sort"
	"unicode/utf8"

	"github.com/xy200303/runbox/sdk/go"
)

// Text requests work on a bounded snapshot. Larger files use the streaming
// path endpoint, which also supports byte ranges.
const MaxTextBytes = 2 << 20
const MaxTextEdits = 64

type TextRange = sandbox.TextRange
type TextPage = sandbox.TextPage

type TextEdit struct {
	OldText   string  `json:"old_text"`
	NewText   *string `json:"new_text"`
	StartLine int     `json:"start_line,omitempty"`
}

func validText(data []byte) bool {
	return utf8.Valid(data) && bytes.IndexByte(data, 0) < 0
}

func lineCount(data []byte) int {
	n := bytes.Count(data, []byte{'\n'})
	if len(data) > 0 && data[len(data)-1] != '\n' {
		n++
	}
	return n
}

// lineStart returns the byte offset of a one-based line, or EOF.
func lineStart(data []byte, line int) int {
	pos := 0
	for i := 1; i < line; i++ {
		n := bytes.IndexByte(data[pos:], '\n')
		if n < 0 {
			return len(data)
		}
		pos += n + 1
		if pos == len(data) {
			break
		}
	}
	return pos
}

func pageText(data []byte, q TextRange) (TextPage, error) {
	var page TextPage
	if q.StartLine < 0 || q.EndLine < 0 || q.MaxBytes < utf8.UTFMax ||
		q.Offset < 0 || q.Offset > len(data) || (q.Offset < len(data) && !utf8.RuneStart(data[q.Offset])) ||
		(q.StartLine != 0 && q.Offset != 0) {
		return page, sandbox.BadRequest("invalid text range or UTF-8 offset")
	}
	page.TotalLines = lineCount(data)
	if q.StartLine > max(page.TotalLines, 1) {
		return page, sandbox.BadRequest("start_line is past the end of the file")
	}
	start := q.Offset
	if q.StartLine > 0 {
		start = lineStart(data, q.StartLine)
	}
	page.StartLine = 1 + bytes.Count(data[:start], []byte{'\n'})
	end := len(data)
	if q.EndLine > 0 {
		if q.EndLine < max(1, q.StartLine, page.StartLine) {
			return page, sandbox.BadRequest("end_line precedes the requested start")
		}
		if q.EndLine < page.TotalLines {
			end = lineStart(data, q.EndLine+1)
		}
	}
	if end-start > q.MaxBytes {
		end = start + q.MaxBytes
		// Prefer complete lines. For a single long line, make progress
		// without splitting a multibyte code point.
		if last := bytes.LastIndexByte(data[start:end], '\n'); last >= 0 {
			end = start + last + 1
		} else {
			for !utf8.RuneStart(data[end]) {
				end--
			}
		}
		page.NextByte = end
	}
	page.Content = string(data[start:end])
	page.EndLine = page.StartLine + lineCount(data[start:end]) - 1
	return page, nil
}

// Match the entire batch against one original document. Never use the
// result of an earlier edit as input for a later one.
func editText(data []byte, edits []TextEdit, limit int64) ([]byte, error) {
	if len(edits) < 1 || len(edits) > MaxTextEdits {
		return nil, sandbox.BadRequest("expected 1 to 64 edits")
	}
	type change struct {
		start, end int
		text       string
	}
	changes := make([]change, 0, len(edits))
	size := int64(len(data))
	for i, edit := range edits {
		old := []byte(edit.OldText)
		if len(old) == 0 || edit.NewText == nil || edit.StartLine < 0 ||
			!validText(old) || !validText([]byte(*edit.NewText)) {
			return nil, sandbox.Errorf(400, "bad_request", "invalid edit %d: supply nonempty old_text and new_text", i)
		}
		first, stop := 0, len(data)
		if edit.StartLine > 0 {
			first = lineStart(data, edit.StartLine)
			if n := bytes.IndexByte(data[first:], '\n'); n >= 0 {
				stop = first + n + 1
			}
		}
		// A line hint restricts where the match starts. The matched text
		// itself may span more than one line.
		window := data[first:min(len(data), stop+len(old)-1)]
		pos := bytes.Index(window, old)
		if pos < 0 {
			return nil, sandbox.Errorf(409, "no_match", "edit %d did not match the original text", i)
		}
		if bytes.Index(window[pos+1:], old) >= 0 {
			return nil, sandbox.Errorf(409, "ambiguous_match", "edit %d has multiple matches; specify start_line or include more context", i)
		}
		pos += first
		changes = append(changes, change{pos, pos + len(old), *edit.NewText})
		size += int64(len(*edit.NewText) - len(old))
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].start < changes[j].start })
	if size > limit {
		return nil, sandbox.TooLarge("edited text exceeds the file limit")
	}
	out := make([]byte, 0, max(0, size))
	prev := 0
	for _, c := range changes {
		if c.start < prev {
			return nil, sandbox.Conflict("overlapping_edits", "edits overlap in the original text")
		}
		out = append(out, data[prev:c.start]...)
		out = append(out, c.text...)
		prev = c.end
	}
	return append(out, data[prev:]...), nil
}
