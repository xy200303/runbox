//go:build linux

package fileops

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

const helperArg = "--internal-workspace-io"

func init() {
	if len(os.Args) != 4 || os.Args[1] != helperArg {
		return
	}
	uid, err := strconv.Atoi(os.Args[2])
	gid, gidErr := strconv.ParseUint(os.Args[3], 10, 32)
	groups, groupErr := os.Getgroups()
	if err != nil || uid <= 0 || os.Geteuid() != uid || os.Getegid() != uid || groupErr != nil || gidErr != nil || (gid == 0 && len(groups) != 0) || (gid != 0 && (len(groups) != 1 || uint32(groups[0]) != uint32(gid))) {
		os.Exit(126)
	}
	serve(".", os.Stdin, os.Stdout)
	os.Exit(0)
}

// Only the child's pipes are inherited. In particular, the parent never opens
// a workspace file to pass to the child.
func spawn(ctx context.Context, dir string, uid int, _ string, gid uint32, in, out *os.File) (func() error, error) {
	if os.Geteuid() != 0 {
		return local(dir, uid, in, out)
	}
	if uid <= 0 {
		return nil, os.ErrPermission
	}
	cmd := exec.CommandContext(ctx, "/proc/self/exe", helperArg, strconv.Itoa(uid), strconv.FormatUint(uint64(gid), 10))
	cmd.Dir = dir
	cmd.Env = []string{"LANG=C.UTF-8", "GOMAXPROCS=2"}
	cmd.Cancel = func() error { return os.ErrProcessDone }
	cmd.WaitDelay = time.Second
	cmd.Stdin, cmd.Stdout = in, out
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(uid), Groups: []uint32{}},
	}
	if gid != 0 {
		cmd.SysProcAttr.Credential.Groups = []uint32{gid}
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	in.Close()
	out.Close()
	return cmd.Wait, nil
}
