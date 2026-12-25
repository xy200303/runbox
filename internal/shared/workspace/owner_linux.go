//go:build linux

package workspace

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const nonblock = syscall.O_NONBLOCK

func statUID(info os.FileInfo) int {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return int(stat.Uid)
	}
	return -1
}

func openChild(root *os.Root, rel string, flags int) (*os.File, error) {
	base, err := root.OpenFile(".", unix.O_PATH|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	fd, err := unix.Openat2(int(base.Fd()), rel, &unix.OpenHow{
		Flags:   uint64(flags | unix.O_CLOEXEC),
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV,
	})
	if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.EXDEV) || errors.Is(err, unix.ENOTDIR) {
		return nil, sandbox.BadRequest("invalid workspace path")
	}
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), rel), nil
}

func childDir(root *os.Root, name string) (*os.Root, error) {
	f, err := openChild(root, name, unix.O_PATH|unix.O_DIRECTORY)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return os.OpenRoot(fmt.Sprintf("/proc/self/fd/%d", f.Fd()))
}

func preservePermissions(src, dst *os.File, mode os.FileMode) error {
	const key = "system.posix_acl_access"
	attr := make([]byte, 65536)
	n, err := unix.Fgetxattr(int(src.Fd()), key, attr)
	switch {
	case err == nil:
		if err = unix.Fsetxattr(int(dst.Fd()), key, attr[:n], 0); err != nil {
			return err
		}
	case errors.Is(err, unix.ENODATA):
		// A temporary file can inherit a default ACL absent from the previous file.
		err = unix.Fremovexattr(int(dst.Fd()), key)
		if err != nil && !errors.Is(err, unix.ENODATA) {
			return err
		}
	case !errors.Is(err, unix.EOPNOTSUPP):
		return err
	}
	return dst.Chmod(mode.Perm())
}
