//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package database

import (
	"golang.org/x/sys/unix"
	"os"
)

func lockVolume(f *os.File) error {
	return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
}
