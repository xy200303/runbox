package workspace

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestEnsureRootAndSingleRoot(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "ws1")
	fresh, err := EnsureRoot(dir, 0)
	if err != nil || !fresh {
		t.Fatalf("EnsureRoot fresh=%v err=%v", fresh, err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0700 {
		t.Fatalf("expected 0700 mode, got %o", info.Mode().Perm())
	}

	single := filepath.Join(base, "single")
	if err := os.Mkdir(single, 0755); err != nil {
		t.Fatal(err)
	}
	fresh, err = EnsureSingleRoot(single, 0)
	if err != nil || !fresh {
		t.Fatalf("EnsureSingleRoot empty mountpoint: fresh=%v err=%v", fresh, err)
	}
	if err := InitDirs(single); err != nil {
		t.Fatal(err)
	}
	fresh, err = EnsureSingleRoot(single, 0)
	if err != nil || fresh {
		t.Fatalf("EnsureSingleRoot populated mountpoint: fresh=%v err=%v", fresh, err)
	}
}
