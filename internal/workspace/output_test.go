package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSnapshotSkipsUnchangedFilesBeforeApplyingLimits(t *testing.T) {
	root := t.TempDir()
	if err := Ensure(root, 0); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "out", name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("a", "unchanged")
	write("b", "old")
	snapshot, err := Scan(root, 0)
	if err != nil {
		t.Fatal(err)
	}
	write("b", "new content")
	write("c", "new")
	got := snapshot.Collect(1, 20)
	if len(got) != 1 || got[0].Path != "out/b" {
		t.Fatalf("files: %+v", got)
	}
	got = snapshot.Collect(5, 3)
	if len(got) != 1 || got[0].Path != "out/c" {
		t.Fatalf("files: %+v", got)
	}
}
