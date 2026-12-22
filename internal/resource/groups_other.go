//go:build !linux

package resource

import (
	"errors"
	"os/exec"
)

func probeGroup(string) error              { return errors.New("identity cgroups require Linux") }
func setLimits(string, KernelLimits) error { return groupError() }
func BindGroup(_ *exec.Cmd, dir string) (func(), error) {
	if dir != "" {
		return nil, groupError()
	}
	return func() {}, nil
}
