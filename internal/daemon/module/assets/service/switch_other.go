//go:build !linux

package service

import (
	"errors"
	"os"
)

func switchTree(staged, live string) error {
	old := staged + ".old"
	if err := os.Rename(live, old); os.IsNotExist(err) {
		return os.Rename(staged, live)
	} else if err != nil {
		return err
	}
	if err := os.Rename(staged, live); err != nil {
		return errors.Join(err, os.Rename(old, live))
	}
	return os.RemoveAll(old)
}
