package service

import (
	"context"
	"io"
	"strings"
	"testing"
	"unicode/utf8"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func TestOutputCaptureSpillsWithPreviewAndLog(t *testing.T) {
	content := "one\ntwo\nthree\nfour\n"
	capture := newOutputCapture(16, outputOptions{MaxLines: 2, MaxTokens: 16}, "exec", false, 1<<20, nil, nil)
	var publishedPath, published string
	for _, chunk := range []string{"one\n", "two\nthree\n", "four\n"} {
		if _, err := capture.write("stdout", []byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	info, err := capture.finish(context.Background(), func(_ context.Context, path string, r io.Reader) error {
		publishedPath = path
		data, readErr := io.ReadAll(r)
		published = string(data)
		return readErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if !info.OutputTruncated || !strings.HasPrefix(info.LogPath, ".logs/exec_") {
		t.Fatalf("info = %+v", info)
	}
	if publishedPath != info.LogPath || published != content {
		t.Fatalf("published path=%q content=%q, want %q", publishedPath, published, content)
	}
	if info.OutputLines != 4 || info.OutputBytes != int64(len(content)) {
		t.Fatalf("stats = %d lines, %d bytes", info.OutputLines, info.OutputBytes)
	}
	if info.Preview != "one\ntwo\n" {
		t.Fatalf("preview = %q", info.Preview)
	}
}

func TestOutputCaptureSmallOutputStaysInline(t *testing.T) {
	capture := newOutputCapture(64, outputOptions{MaxLines: 4, MaxTokens: 64}, "exec", false, 1<<20, nil, nil)
	if _, err := capture.write("stdout", []byte("ok\n")); err != nil {
		t.Fatal(err)
	}
	published := false
	info, err := capture.finish(context.Background(), func(context.Context, string, io.Reader) error {
		published = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if published || info.LogPath != "" || info.OutputTruncated || info.Preview != "ok\n" {
		t.Fatalf("small output info = %+v, published = %v", info, published)
	}
}

func TestOutputCaptureExplicitLogBelowLimit(t *testing.T) {
	capture := newOutputCapture(64, outputOptions{LogPath: "work/run.log"}, "exec", false, 1<<20, nil, nil)
	if _, err := capture.write("stdout", []byte("ok\n")); err != nil {
		t.Fatal(err)
	}
	var published string
	info, err := capture.finish(context.Background(), func(_ context.Context, path string, r io.Reader) error {
		data, readErr := io.ReadAll(r)
		published = string(data)
		if path != "work/run.log" {
			t.Errorf("path = %q", path)
		}
		return readErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if info.LogPath != "work/run.log" || info.OutputTruncated || published != "ok\n" {
		t.Fatalf("explicit log info = %+v, published = %q", info, published)
	}
}

func TestOutputTextBudgets(t *testing.T) {
	for _, tc := range []struct {
		input         string
		lines, tokens int
		want          string
	}{
		{"hello world", 0, 1, "hello"},
		{"hello world", 0, 2, "hello world"},
		{"中文\n第二行", 1, 20, "中文\n"},
		{"a\r\nb\nc", 2, 20, "a\r\nb\n"},
		{"\n\nlast", 1, 0, "\n"},
		{"hello world\nnext", 1, 1, "hello"},
		{"hello world\nnext", 0, 0, "hello world\nnext"},
		{"hello world\nnext", 1 << 30, 1 << 30, "hello world\nnext"},
	} {
		got, err := textPrefix(tc.input, tc.lines, tc.tokens)
		if err != nil || got != tc.want {
			t.Fatalf("prefix(%+v)=%q err=%v", tc, got, err)
		}
	}
	for _, text := range []string{"中文 English 🧑‍💻\n🎉文件", strings.Repeat("work", 5000), "\r\n\r\nnext line"} {
		for n := 1; n <= 8; n++ {
			got, err := textPrefix(text, 0, n)
			count, countErr := outputCodec().Count(got)
			if err != nil || countErr != nil || count > n || !utf8.ValidString(got) || !strings.HasPrefix(text, got) {
				t.Fatalf("tokens=%d prefix=%q count=%d err=%v/%v", n, got, count, err, countErr)
			}
		}
	}
	if _, err := limitTextPage(sandbox.TextPage{Content: "🧑abc"}, sandbox.TextRange{MaxTokens: 1}); err == nil {
		t.Fatal("unreadable character should return an error, not an empty page")
	}
}

func TestOutputTokenBudgetAcrossWrites(t *testing.T) {
	for _, input := range []string{"hello world", "你好世界\n第二行", "hello 🧑‍💻 world"} {
		var sent strings.Builder
		capture := newOutputCapture(4096, outputOptions{MaxTokens: 1}, "exec", true, 4096, &sent, &sent)
		for i := range len(input) {
			if _, err := capture.write("stdout", []byte(input[i:i+1])); err != nil {
				t.Fatal(err)
			}
		}
		var logged string
		result, err := capture.finish(t.Context(), func(_ context.Context, _ string, r io.Reader) error {
			b, e := io.ReadAll(r)
			logged = string(b)
			return e
		})
		if err != nil || !result.OutputTruncated || logged != input || !utf8.ValidString(sent.String()) || !strings.HasPrefix(input, sent.String()) {
			t.Fatalf("sent=%q logged=%q result=%+v err=%v", sent.String(), logged, result, err)
		}
		if n, err := outputCodec().Count(sent.String()); n != 1 || err != nil {
			t.Fatalf("sent=%q tokens=%d err=%v", sent.String(), n, err)
		}
	}
}

func TestOutputBinaryTailPreservesLog(t *testing.T) {
	var sent strings.Builder
	c := newOutputCapture(4096, outputOptions{MaxTokens: 2}, "terminal", true, 4096, &sent, nil)
	input := "ok" + strings.Repeat("\x80", 1024)
	if _, err := io.WriteString(c.stdoutWriter(), input); err != nil {
		t.Fatal(err)
	}
	var logged string
	result, err := c.finish(t.Context(), func(_ context.Context, _ string, r io.Reader) error {
		data, e := io.ReadAll(r)
		logged = string(data)
		return e
	})
	if err != nil || result.Preview != "ok" || sent.String() != "ok" || !result.OutputTruncated || logged != input {
		t.Fatalf("result=%+v sent=%q logged length=%d error=%v", result, sent.String(), len(logged), err)
	}
}

func TestTerminalTailAndOverflowLog(t *testing.T) {
	for _, tc := range []struct {
		name                string
		size, lines, tokens int
		chunks              []string
		logOnOverflow       bool
		path, tail          string
		wantLog             bool
	}{
		{"no log by default", 8, 1, 0, []string{"a\nb\n", "c\nd\n", "e\n"}, false, "", "e\n", false},
		{"exact", 6, 2, 0, []string{"ab\n", "cd\n"}, true, "my.log", "ab\ncd\n", false},
		{"custom log", 64, 1, 0, []string{"old\r\n", "new\r\n"}, true, "my.log", "new\r\n", true},
		{"always log", 64, 0, 0, []string{"hello"}, false, "my.log", "hello", true},
		{"single oversized write", 6, 2, 0, []string{"long first\n", "one\ntwo\nthree\n"}, true, "", "three\n", true},
		{"wrap mid rune", 7, 2, 0, []string{"中文", "世界"}, true, "", "世界", true},
		{"line and token", 64, 1, 1, []string{"old\nhello", " world"}, true, "", " world", true},
		{"last partial line", 12, 2, 0, []string{"01\n02\n03\n04\n", "05"}, true, "", "04\n05", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent strings.Builder
			c := newTerminalCapture(tc.size, outputOptions{MaxLines: tc.lines, MaxTokens: tc.tokens, LogPath: tc.path}, tc.logOnOverflow, 4096, &sent)
			for _, chunk := range tc.chunks {
				if _, err := io.WriteString(c.stdoutWriter(), chunk); err != nil {
					t.Fatal(err)
				}
				if len(c.preview) > tc.size {
					t.Fatal("unbounded ring")
				}
			}
			input := strings.Join(tc.chunks, "")
			var log string
			info, err := c.finish(t.Context(), func(_ context.Context, path string, r io.Reader) error {
				if !tc.wantLog || (tc.path != "" && path != tc.path) {
					t.Fatalf("unexpected log at %q", path)
				}
				data, e := io.ReadAll(r)
				log = string(data)
				return e
			})
			if err != nil || sent.String() != input || info.Preview != tc.tail || info.OutputTruncated != (input != tc.tail) || (info.LogPath != "") != tc.wantLog || (tc.wantLog && log != input) {
				t.Fatalf("sent=%q log=%q result=%+v error=%v", sent.String(), log, info, err)
			}
		})
	}
}
