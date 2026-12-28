//go:build linux

package service

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

func switchTree(staged, live string) error {
	err := unix.Renameat2(unix.AT_FDCWD, staged, unix.AT_FDCWD, live, unix.RENAME_EXCHANGE)
	if errors.Is(err, unix.ENOENT) {
		return os.Rename(staged, live)
	}
	return err
}
