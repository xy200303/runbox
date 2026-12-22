//go:build linux

package resource

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// Do not enable controllers on the host or change the service's own cgroup.
// A disposable child checks both writable controller files and clone3 support.
func probeGroup(root string) error {
	var fs unix.Statfs_t
	var st unix.Stat_t
	if os.Geteuid() != 0 || unix.Statfs(root, &fs) != nil || fs.Type != unix.CGROUP2_SUPER_MAGIC ||
		unix.Lstat(root, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != 0 || st.Mode&0022 != 0 {
		return errors.New("RUNBOX_CGROUP_ROOT requires a service-owned delegated cgroup v2 directory")
	}
	dir, err := os.MkdirTemp(root, ".runbox-probe-")
	if err != nil {
		return fmt.Errorf("create cgroup probe: %w", err)
	}
	defer os.Remove(dir)
	if err = setLimits(dir, KernelLimits{}); err != nil {
		return fmt.Errorf("probe cgroup controllers: %w", err)
	}
	cmd := exec.Command("/bin/true")
	cmd.Env = []string{}
	done, err := BindGroup(cmd, dir)
	if err != nil {
		return err
	}
	defer done()
	if err = cmd.Run(); err != nil {
		return fmt.Errorf("start process in delegated cgroup: %w", err)
	}
	return nil
}

func setLimits(dir string, k KernelLimits) error {
	values := controlValues(k)
	for _, name := range []string{"cpu.max", "cpu.weight", "pids.max", "memory.swap.max", "memory.high", "memory.max"} {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		_, err = f.WriteString(values[name])
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

// Use CLONE_INTO_CGROUP so even the first instruction runs in the assigned
// leaf. Failure is terminal for the launch. Never fall back to moving a PID.
func BindGroup(cmd *exec.Cmd, dir string) (func(), error) {
	if dir == "" {
		return func() {}, nil
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, groupError()
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.UseCgroupFD = true
	cmd.SysProcAttr.CgroupFD = int(f.Fd())
	return func() { _ = f.Close() }, nil
}
