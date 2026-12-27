package workspace

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// Both parent directories are open. MoveFile fails when the destination exists.
func renameNew(src *os.Root, name string, dst *os.Root, to string) error {
	for _, part := range []string{name, to} {
		if !filepath.IsLocal(part) || filepath.Base(part) != part || strings.Contains(part, ":") || strings.TrimRight(part, ". ") != part {
			return fs.ErrInvalid
		}
	}
	from, err := windows.UTF16PtrFromString(filepath.Join(src.Name(), name))
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(filepath.Join(dst.Name(), to))
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, target, 0)
}
