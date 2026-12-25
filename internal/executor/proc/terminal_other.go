//go:build !linux

package proc

import (
	"context"
	"errors"
	"io"
)

func RunTerminal(context.Context, Spec, uint16, uint16, <-chan TerminalInput, func() error, io.Writer) (int, error) {
	return 0, errors.New("interactive terminals require Linux")
}
