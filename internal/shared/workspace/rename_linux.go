package workspace

import (
	"os"

	"golang.org/x/sys/unix"
)

func renameNew(src *os.Root, name string, dst *os.Root, to string) error {
	from, err := src.Open(".")
	if err != nil {
		return err
	}
	defer from.Close()
	target, err := dst.Open(".")
	if err != nil {
		return err
	}
	defer target.Close()
	return unix.Renameat2(int(from.Fd()), name, int(target.Fd()), to, unix.RENAME_NOREPLACE)
}
