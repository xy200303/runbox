//go:build linux

package fileops

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"github.com/xy200303/runbox/internal/resource"
)

const helperArg = "--internal-workspace-io"

func init() {
	if len(os.Args) != 3 || os.Args[1] != helperArg {
		return
	}
	uid, err := strconv.Atoi(os.Args[2])
	groups, groupErr := os.Getgroups()
	if err != nil || uid <= 0 || os.Geteuid() != uid || os.Getegid() != uid || groupErr != nil || len(groups) != 0 {
		os.Exit(126)
	}
	serve(".", os.Stdin, os.Stdout)
	os.Exit(0)
}

// Only the child's pipes are inherited. In particular, the parent never opens
// a workspace file to pass to the child.
func spawn(ctx context.Context, dir string, uid int, group string, in, out *os.File) (func() error, error) {
	if os.Geteuid() != 0 {
		if group != "" {
			return nil, os.ErrPermission
		}
		return local(dir, uid, in, out)
	}
	if uid <= 0 {
		return nil, os.ErrPermission
	}
	cmd := exec.CommandContext(ctx, "/proc/self/exe", helperArg, strconv.Itoa(uid))
	cmd.Dir = dir
	cmd.Env = []string{"LANG=C.UTF-8", "GOMAXPROCS=2"}
	// Closing the input pipe on cancellation lets the writer roll back
	// and unlink its temporary file. Bound shutdown if the child is stuck.
	cmd.Cancel = func() error { return os.ErrProcessDone }
	cmd.WaitDelay = time.Second
	cmd.Stdin, cmd.Stdout = in, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(uid), Groups: []uint32{}}}
	releaseGroup, err := resource.BindGroup(cmd, group)
	if err != nil {
		return nil, err
	}
	err = cmd.Start()
	releaseGroup()
	if err != nil {
		return nil, err
	}
	in.Close()
	out.Close()
	return cmd.Wait, nil
}
