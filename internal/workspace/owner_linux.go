//go:build linux

package workspace

import (
	"os"
	"syscall"
)

const nonblock = syscall.O_NONBLOCK

func statUID(info os.FileInfo) int {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return int(stat.Uid)
	}
	return -1
}
