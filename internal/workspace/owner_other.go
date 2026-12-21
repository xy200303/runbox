//go:build !linux

package workspace

import (
	"os"
)

const nonblock = 0

func statUID(os.FileInfo) int { return -1 }
