//go:build !linux

package workspace

import (
	"os"
	"strings"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const nonblock = 0

func statUID(os.FileInfo) int { return -1 }

func openChild(root *os.Root, rel string, flags int) (*os.File, error) {
	current := ""
	for _, part := range strings.Split(rel, "/") {
		current += part
		info, err := root.Lstat(current)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, sandbox.BadRequest("link not allowed")
		}
		current += "/"
	}
	return root.OpenFile(rel, flags, 0)
}
func childDir(root *os.Root, name string) (*os.Root, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, sandbox.BadRequest("expected a directory")
	}
	return root.OpenRoot(name)
}
func preservePermissions(_, dst *os.File, mode os.FileMode) error { return dst.Chmod(mode.Perm()) }
