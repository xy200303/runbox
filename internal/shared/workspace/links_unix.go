//go:build unix

package workspace

import (
	"os"
	"syscall"
)

// NoOtherLinks rejects multiple names for an open file. A concurrent atomic
// replacement can unlink a descriptor after open, leaving zero names.
func NoOtherLinks(_ *os.File, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink <= 1
}
