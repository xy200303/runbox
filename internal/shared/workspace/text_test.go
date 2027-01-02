package workspace

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf8"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func TestTextPageContinuation(t *testing.T) {
	for _, input := range []string{"", "ab", "12\n\n", "一😄二😄三\nabc\r\n尾巴", "\n一二三四\n\n", "a\nb\nc\nd\ne\n"} {
		for n := 4; n < 12; n++ {
			q := TextRange{MaxBytes: n}
			got := ""
			for {
				page, err := streamPage(bytes.NewReader([]byte(input)), q, MaxTextBytes)
				if err != nil || !utf8.ValidString(page.Content) || len(page.Content) > n {
					t.Fatalf("%q: %+v %v", input, page, err)
				}
				got += page.Content
				if page.NextByte == 0 {
					break
				}
				if page.NextByte <= q.Offset {
					t.Fatal("cursor did not advance")
				}
				q.Offset = page.NextByte
			}
			if got != input {
				t.Fatalf("got %q, want %q", got, input)
			}
		}
	}
	_, err := streamPage(bytes.NewReader([]byte("你好")), TextRange{Offset: 1, MaxBytes: 4}, MaxTextBytes)
	if err == nil {
		t.Fatal("accepted offset inside a UTF-8 codepoint")
	}
}

func TestTextBatchMatchesOriginal(t *testing.T) {
	replace := func(before, after string) TextEdit { return TextEdit{OldText: before, NewText: &after} }
	original := []byte("\ufefffirst\r\nx\r\nx\r\nlast")
	second := replace("x", "first")
	second.StartLine = 3
	got, err := editText(original, []TextEdit{second, replace("last", ""), replace("first", "A")}, 1024)
	if err != nil || string(got) != "\ufeffA\r\nx\r\nfirst\r\n" {
		t.Fatalf("%q, %v", got, err)
	}
	for name, edits := range map[string][]TextEdit{
		"no_match":          {replace("x0", "z")},
		"ambiguous_match":   {replace("x", "z")},
		"overlapping_edits": {replace("first", "z"), replace("irs", "X")},
		"bad_request":       {{OldText: "x"}},
	} {
		_, err := editText(original, edits, 1024)
		var e *sandbox.Error
		if !errors.As(err, &e) || e.Code != name {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := editText([]byte("aaa"), []TextEdit{replace("aa", "b")}, 10); err == nil {
		t.Fatal("ignored overlapping occurrences")
	}
	if _, err := editText([]byte("a"), []TextEdit{replace("a", "bc")}, 1); err == nil {
		t.Fatal("accepted oversized result")
	}
}

func TestTextLinksAndIndependentWrites(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	change := TextChange{Content: []byte("abcd")}
	_, err := ChangeText(root, "example", change, 32)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ChangeText(root, "other", change, 32); err != nil {
		t.Fatal(err)
	}
	if _, err := ChangeText(root, "example", TextChange{Content: []byte("a")}, 32); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skip(err)
	}
	if _, err := ChangeText(root, "link/escape", change, 32); err == nil {
		t.Fatal("wrote through a symlink")
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Fatalf("outside: %v %v", entries, err)
	}
	if err := os.Symlink("example", filepath.Join(root, "ref")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadText(root, "ref", TextRange{MaxBytes: 4}, 32); err == nil {
		t.Fatal("read through symlink")
	}
	if _, err := ChangeText(root, "ref", change, 32); err == nil {
		t.Fatal("overwrote a symlink")
	}
}

// Snapshot implementation used as an oracle for streaming pagination.
func referencePage(data []byte, q TextRange) (TextPage, error) {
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
	page.StartByte = start
	page.Content = string(data[start:end])
	page.EndLine = page.StartLine + lineCount(data[start:end]) - 1
	return page, nil
}

func TestStreamingMatchesSnapshot(t *testing.T) {
	for _, data := range [][]byte{
		nil, []byte("\n\nab"), []byte("前\n尾\n"),
		append(bytes.Repeat([]byte("x"), blockSize-2), []byte("😄\nhello\n尾")...),
		bytes.Repeat([]byte("ab\ncd中文\n"), 9002),
		append(bytes.Repeat([]byte("z"), blockSize*2-1), []byte("好\n")...),
	} {
		for _, offset := range []int{0, 1, 2, blockSize - 2, blockSize, blockSize + 2, len(data)} {
			for _, start := range []int{0, 1, 3, 8001} {
				if start > 0 && offset > 0 {
					continue
				}
				for _, end := range []int{0, 1, 2, 3, 9000} {
					for _, size := range []int{4, 12, blockSize, blockSize * 3} {
						q := TextRange{Offset: offset, StartLine: start, EndLine: end, MaxBytes: size}
						want, e1 := referencePage(data, q)
						got, e2 := streamPage(bytes.NewReader(data), q, MaxTextBytes)
						if (e1 == nil) != (e2 == nil) || (e1 == nil && got != want) {
							t.Fatalf("len=%d q=%+v: errors %v/%v, bytes %d/%d, lines %d/%d, next %d/%d", len(data), q, e1, e2, len(want.Content), len(got.Content), want.TotalLines, got.TotalLines, want.NextByte, got.NextByte)
						}
					}
				}
			}
		}
	}
	for _, tail := range [][]byte{{0}, {0xf0, 0x9f}, {0xff}} {
		data := append(bytes.Repeat([]byte("a"), blockSize-1), tail...)
		if _, err := streamPage(bytes.NewReader(data), TextRange{MaxBytes: 4}, MaxTextBytes); err == nil {
			t.Fatal("accepted malformed suffix")
		}
	}
}

func BenchmarkReadTextPage(b *testing.B) {
	data := bytes.Repeat([]byte("abcdefg\n"), MaxTextBytes/8)
	q := TextRange{StartLine: 401, EndLine: 500, MaxBytes: 4096}
	for _, method := range []string{"snapshot", "stream"} {
		b.Run(method, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(data)))
			for b.Loop() {
				r := bytes.NewReader(data)
				if method == "snapshot" {
					snapshot, err := io.ReadAll(io.LimitReader(r, MaxTextBytes+1))
					if err != nil || !validText(snapshot) {
						b.Fatal("invalid snapshot")
					}
					if _, err = referencePage(snapshot, q); err != nil {
						b.Fatal(err)
					}
				} else if _, err := streamPage(r, q, MaxTextBytes); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
