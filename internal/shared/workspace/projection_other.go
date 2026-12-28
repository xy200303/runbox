//go:build !linux

package workspace

import (
	"os"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func guarded(os.FileInfo, int) bool     { return false }
func ManagedLink(info os.FileInfo) bool { return info.Mode()&(os.ModeIrregular|os.ModeSymlink) != 0 }
func ManagedMetadata(name string, info os.FileInfo) bool {
	return Reserved(name) && info.Mode().IsRegular()
}
func (v View) Project(_ string, _ int) error {
	if len(v.Targets) > 0 {
		return sandbox.Forbidden("read-only mounts require a Linux sandbox")
	}
	return nil
}

func InitDesktopBind(string, int) error { return nil }

// Docker Desktop represents Linux links as reparse points on the host.
// Check the projection index, but never resolve a host path through the link.
func recognizedLink(dir, rel string, info os.FileInfo) bool { return RegisteredLink(dir, rel, info) }
