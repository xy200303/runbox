//go:build !windows

package docker

import (
	"context"
	"errors"
	"net"
)

func dialNamedPipe(_ context.Context, _ string) (net.Conn, error) {
	return nil, errors.New("windows named pipe transport is only available on Windows")
}
