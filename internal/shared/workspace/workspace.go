// Package workspace manages the files and lifecycle of individual workspaces.
package workspace

import (
	"errors"
	"fmt"
	"os"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// ErrOwner signals a mismatched UID without exposing a host path.
var ErrOwner = errors.New("invalid workspace owner or directory")

// VerifyRoot checks only the private root itself. It never walks or repairs contents.
func VerifyRoot(dir string, uid int) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("invalid workspace directory")
	}
	if uid > 0 && statUID(info) != uid && !guarded(info, uid) {
		return ErrOwner
	}
	return nil
}

// EnsureRoot is the only privileged setup. The parent is owned by Runbox.
// Refuse stale or foreign data instead of modifying its permissions.
func EnsureRoot(dir string, uid int) (bool, error) {
	err := os.Mkdir(dir, 0700)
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

// EnsureSingleRoot prepares a bind-mounted root directory for a single-tenant
// container. Non-empty directories with mismatched ownership are rejected.
func EnsureSingleRoot(dir string, uid int) (bool, error) {
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return EnsureRoot(dir, uid)
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, fmt.Errorf("invalid workspace directory")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	if uid > 0 && statUID(info) != uid && !guarded(info, uid) {
		if len(entries) != 0 {
			return false, ErrOwner
		}
		if err := os.Lchown(dir, uid, uid); err != nil {
			return false, err
		}
	}
	if len(entries) == 0 {
		if err := os.Chmod(dir, 0700); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, VerifyRoot(dir, uid)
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
