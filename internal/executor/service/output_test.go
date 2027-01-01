package service

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestOutputLineHelpers(t *testing.T) {
	text := "a\nb\nc"
	if got := firstLines(text, 2); got != "a\nb\n" {
		t.Fatalf("firstLines = %q", got)
	}
	if got := lastLines(text, 2); got != "b\nc" {
		t.Fatalf("lastLines = %q", got)
	}
	if got := firstLines(text, 1); got != "a\n" {
		t.Fatalf("firstLines one = %q", got)
	}
	if got := lastLines(text, 1); got != "c" {
		t.Fatalf("lastLines one = %q", got)
	}
	terminated := "a\nb\n"
	if got := lastLines(terminated, 1); got != "b\n" {
		t.Fatalf("lastLines terminated = %q", got)
	}
}

func TestOutputCaptureSpillsWithPreviewAndLog(t *testing.T) {
	content := "one\ntwo\nthree\nfour\n"
	capture := newOutputCapture(16, outputOptions{MaxLines: 2, MaxBytes: 16}, "exec", false, 1<<20, nil, nil)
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
	if !strings.Contains(info.Preview, "bytes truncated") || strings.Contains(info.Preview, "three") {
		t.Fatalf("preview = %q", info.Preview)
	}
}

func TestOutputCaptureSmallOutputStaysInline(t *testing.T) {
	capture := newOutputCapture(64, outputOptions{MaxLines: 4, MaxBytes: 64}, "exec", false, 1<<20, nil, nil)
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
