//go:build !linux

package fileops

import (
	"context"
	"os"
)

func spawn(_ context.Context, dir string, uid int, group string, _ uint32, in, out *os.File) (func() error, error) {
	if group != "" {
		return nil, os.ErrPermission
	}
	return local(dir, uid, in, out)
}
