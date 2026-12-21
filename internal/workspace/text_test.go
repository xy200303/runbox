package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf8"

	"github.com/xy200303/runbox/sdk/go"
)

func TestTextPageContinuation(t *testing.T) {
	for _, input := range []string{"", "ab", "12\n\n", "一😄二😄三\nabc\r\n尾巴", "\n一二三四\n\n", "a\nb\nc\nd\ne\n"} {
		for n := 4; n < 12; n++ {
			q := TextRange{MaxBytes: n}
			got := ""
			for {
				page, err := pageText([]byte(input), q)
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
	_, err := pageText([]byte("你好"), TextRange{Offset: 1, MaxBytes: 4})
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

func TestTextLinksAndQuota(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	change := TextChange{Content: []byte("abcd")}
	_, err := ChangeText(root, "example", 0, change, 32, 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ChangeText(root, "other", 0, change, 32, 4); err == nil {
		t.Fatal("quota ignored")
	}
	if _, err := ChangeText(root, "example", 0, TextChange{Content: []byte("a")}, 32, 2); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skip(err)
	}
	if _, err := ChangeText(root, "link/escape", 0, change, 32, 0); err == nil {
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
	if _, err := ChangeText(root, "ref", 0, change, 32, 0); err == nil {
		t.Fatal("overwrote a symlink")
	}
}
