// Package workspace manages the files and lifecycle of individual workspaces.
package workspace

import (
	"fmt"
	"os"

	"github.com/xy200303/runbox/sdk/go"
)

// VerifyRoot checks only the private root itself. It never walks or repairs contents.
func VerifyRoot(dir string, uid int) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || (uid > 0 && statUID(info) != uid) {
		return fmt.Errorf("invalid workspace owner or directory")
	}
	return nil
}

// EnsureRoot is the only privileged setup. The parent is owned by Runbox.
// Refuse stale or foreign data instead of modifying its permissions.
func EnsureRoot(dir string, uid int) (bool, error) {
	err := os.Mkdir(dir, 0750)
	if os.IsExist(err) {
		return false, VerifyRoot(dir, uid)
	}
	if err != nil {
		return false, err
	}
	if uid > 0 {
		if err = os.Lchown(dir, uid, uid); err != nil {
			_ = os.Remove(dir)
			return false, err
		}
	}
	return true, nil
}

// InitDirs runs after the worker has assumed the workspace UID.
func InitDirs(dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range []string{sandbox.KindOut, ".tmp", ".cache", ".config", ".local", ".npm-global", ".npm-cache"} {
		if err := root.Mkdir(name, 0700); err != nil {
			return err
		}
	}
	return nil
}
