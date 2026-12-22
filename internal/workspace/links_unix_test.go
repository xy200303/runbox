//go:build unix

package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConcurrentReplacementIsNotAnExtraHardLink(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "file")
	alias := filepath.Join(dir, "alias")
	next := filepath.Join(dir, "next")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	check := func(want bool) {
		t.Helper()
		info, err := f.Stat()
		if err != nil {
			t.Fatal(err)
		}
		if NoOtherLinks(f, info) != want {
			t.Fatalf("wanted no other hard links = %t", want)
		}
	}
	check(true)
	if err := os.Link(name, alias); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(next, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, name); err != nil {
		t.Fatal(err)
	}
	check(true)
}
