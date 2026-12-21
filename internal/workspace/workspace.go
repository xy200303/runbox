// Package workspace manages the files and lifecycle of individual workspaces.
package workspace

import (
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/xy200303/runbox/sdk/go"
)

// Ensure prepares the private directory and hands newly created entries to
// its owner. UID zero leaves ownership unchanged for local development.
func Ensure(workspace string, uid int) error {
	// The workspaces root is runner-owned, so the workspace path cannot
	// normally be a link. Replace anything unexpected before using it as a
	// root for MkdirAll/Chmod, both of which follow symlinks.
	if info, err := os.Lstat(workspace); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			if err := os.RemoveAll(workspace); err != nil {
				return err
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	createdRoot := false
	if _, err := os.Lstat(workspace); os.IsNotExist(err) {
		createdRoot = true
	}
	if err := os.MkdirAll(workspace, 0o750); err != nil {
		return err
	}
	if err := os.Chmod(workspace, 0o750); err != nil {
		return err
	}
	if uid > 0 && createdRoot {
		if err := os.Lchown(workspace, uid, uid); err != nil {
			return err
		}
	}
	specs := []struct {
		rel  string
		mode fs.FileMode
	}{
		{sandbox.KindFiles, 0o750},
		{sandbox.KindOut, 0o750},
		{".tmp", 0o700},
		{".cache", 0o700},
		{".config", 0o700},
		{".local", 0o700},
		{".npm-global", 0o700},
		{".npm-cache", 0o700},
	}
	for _, spec := range specs {
		created, err := ensureSubdir(workspace, spec.rel, spec.mode)
		if err != nil {
			return err
		}
		if uid > 0 && created {
			full := filepath.Join(workspace, filepath.FromSlash(spec.rel))
			if err := os.Lchown(full, uid, uid); err != nil {
				return err
			}
		}
	}

	return nil
}

// RepairOwnership corrects a workspace imported from another UID range.
// The common case only checks the three top-level directories.
func RepairOwnership(root string, uid int) error {
	if uid == 0 {
		return nil
	}
	needs := false
	for _, candidate := range []string{root, filepath.Join(root, sandbox.KindFiles), filepath.Join(root, sandbox.KindOut)} {
		info, err := os.Stat(candidate)
		if err != nil {
			continue
		}
		if statUID(info) != uid {
			needs = true
			break
		}
	}
	if !needs {
		return nil
	}
	return filepath.WalkDir(root, func(current string, _ os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if chownErr := os.Lchown(current, uid, uid); chownErr != nil {
			return chownErr
		}
		return nil
	})
}

// LastModified returns the most recent modification in the workspace tree.
func LastModified(root string) (time.Time, error) {
	info, err := os.Stat(root)
	if err != nil {
		return time.Time{}, err
	}
	latest := info.ModTime()
	err = filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		entryInfo, err := entry.Info()
		if err != nil {
			return nil
		}
		if entryInfo.ModTime().After(latest) {
			latest = entryInfo.ModTime()
		}
		return nil
	})
	return latest, err
}
