package workspace

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/xy200303/runbox/sdk/go"
)

// resolvedPath handles symlinks inside the workspace, including absolute ones.
// Use the returned relative name with os.Root even after validation, since
// a running process can change any path component before it is opened.
func resolvedPath(root, rel string) (string, error) {
	if rel == "." {
		return rel, nil
	}
	clean, err := sandbox.NormalizeRel(rel)
	if err != nil {
		return "", err
	}
	full := filepath.Join(root, filepath.FromSlash(clean))
	if !filepath.IsLocal(filepath.FromSlash(clean)) {
		return "", sandbox.BadRequest("path escapes the workspace")
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", sandbox.NotFound("workspace not found")
	}
	resolved, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", sandbox.NotFound("file not found")
	}
	relative, err := filepath.Rel(resolvedRoot, resolved)
	if err != nil || !filepath.IsLocal(relative) {
		return "", sandbox.BadRequest("path escapes the workspace")
	}
	return filepath.ToSlash(relative), nil
}

// ensureSubdir creates rel below root one segment at a time. A user-writable
// workspace means a command can replace files/ or out/ with a symlink; mkdir
// and chmod would then follow it as root. Replace such entries instead.
func ensureSubdir(root, rel string, mode fs.FileMode) (bool, error) {
	clean, err := sandbox.NormalizeRel(rel)
	if err != nil {
		return false, err
	}
	current := root
	created := false
	for _, segment := range strings.Split(clean, "/") {
		current = filepath.Join(current, segment)
		info, err := os.Lstat(current)
		switch {
		case err == nil:
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				if removeErr := os.RemoveAll(current); removeErr != nil {
					return created, removeErr
				}
				if mkErr := os.Mkdir(current, mode); mkErr != nil {
					return created, mkErr
				}
				created = true
			}
		case os.IsNotExist(err):
			if mkErr := os.Mkdir(current, mode); mkErr != nil {
				return created, mkErr
			}
			created = true
		default:
			return created, err
		}
		// Do not chmod existing entries: the workspace is writable by its
		// identity, and chmod follows symlinks. The 0750 workspace root is
		// enough to stop another UID from traversing it.
	}
	return created, nil
}
