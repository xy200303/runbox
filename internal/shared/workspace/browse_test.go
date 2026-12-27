package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestBrowseOnePage(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "目录 1")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for i := range 103 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprint(i)), []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	first, err := Browse(root, "目录 1", 0)
	if err != nil || len(first.Entries) != 100 || first.Next != 100 {
		t.Fatalf("first page: %d %v", len(first.Entries), err)
	}
	second, err := Browse(root, "目录 1", first.Next)
	if err != nil || len(second.Entries) != 3 || second.Next != 0 {
		t.Fatalf("second page: %d %v", len(second.Entries), err)
	}
	seen := map[string]bool{}
	for _, entry := range append(first.Entries, second.Entries...) {
		if seen[entry.Name] || entry.Size != 4 || entry.Path != "目录 1/"+entry.Name {
			t.Fatalf("entry %+v", entry)
		}
		seen[entry.Name] = true
	}
	for _, rel := range []string{"..", "/", "../sibling", "C:/Windows", "a\\b", "目录 1/1", "目录 1/..", "a//b"} {
		if _, err = Browse(root, rel, 0); err == nil {
			t.Fatalf("unsafe path %q", rel)
		}
	}
	if err = os.Symlink(dir, filepath.Join(root, "link")); err == nil {
		if _, err = Browse(root, "link", 0); err == nil {
			t.Fatal("directory symlink followed")
		}
	}
}

func TestEditorText(t *testing.T) {
	root := t.TempDir()
	const file = "示例.py"
	src := []byte("\xef\xbb\xbf你好\r\n")
	full := filepath.Join(root, file)
	if err := os.WriteFile(full, src, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := EditorText(root, file, nil, int64(len(src)))
	if err != nil || string(data) != string(src) {
		t.Fatalf("read %q: %v", data, err)
	}
	for _, content := range [][]byte{{0}, {0xff}, make([]byte, 1024)} {
		if _, err := EditorText(root, file, &content, 128); err == nil {
			t.Fatal("invalid edit accepted")
		}
	}
	if data, err := os.ReadFile(full); err != nil || string(data) != string(src) {
		t.Fatalf("failed edit changed file: %v", err)
	}
	empty := []byte{}
	for _, path := range []string{"missing", "..", "../other"} {
		if _, err := EditorText(root, path, &empty, 128); err == nil {
			t.Fatalf("accepted %q", path)
		}
	}
	before, err := os.Stat(full)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EditorText(root, file, &empty, 128); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(full)
	if err != nil || after.Size() != 0 || before.Mode().Perm() != after.Mode().Perm() {
		t.Fatalf("truncate changed permissions or failed: %v", err)
	}
}
