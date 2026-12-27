//go:build !linux && !darwin && !windows

package workspace

import (
	"errors"
	"os"
)

func renameNew(src *os.Root, name string, dst *os.Root, to string) error {
	return errors.ErrUnsupported
}
