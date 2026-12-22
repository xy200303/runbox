//go:build linux

package executor

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"time"

	"github.com/creack/pty"

	"github.com/xy200303/runbox/internal/resource"
)

// RunTerminal creates a fresh session with a controlling tty. Retain the
// credential chosen by commandFor while letting pty create the process group.
func RunTerminal(ctx context.Context, spec Spec, cols, rows uint16, input <-chan TerminalInput, ready func() error, output io.Writer) (int, error) {
	cmd := commandFor(spec.UID, spec.UID > 0, spec.Dir, spec.Command, append(spec.mirrorEnv(), "TERM=xterm-256color"))
	cmd.SysProcAttr.Setpgid = false
	releaseGroup, err := resource.BindGroup(cmd, spec.Group)
	if err != nil {
		return 0, err
	}
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	releaseGroup()
	if err != nil {
		return 0, err
	}
	defer master.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	writes := make(chan error, 1)
	session, stopIO := context.WithCancel(ctx)
	defer stopIO()
	go func() {
		for {
			select {
			case <-session.Done():
				return
			case msg, ok := <-input:
				if !ok {
					writes <- ErrCanceled
					return
				}
				var err error
				if msg.Cols > 0 {
					err = pty.Setsize(master, &pty.Winsize{Cols: msg.Cols, Rows: msg.Rows})
				} else {
					_, err = io.WriteString(master, msg.Data)
				}
				if err != nil {
					writes <- err
					return
				}
			}
		}
	}()
	if err := ready(); err != nil {
		return 0, stop(cmd.Process.Pid, done, ErrCanceled)
	}
	copied := make(chan struct{})
	go func() { defer close(copied); _, _ = io.Copy(output, master) }()
	timer := time.NewTimer(spec.Timeout)
	defer timer.Stop()
	select {
	case err := <-done:
		// PTYs can stay open after the shell exits if a child inherited them.
		select {
		case <-copied:
		case <-time.After(300 * time.Millisecond):
		case <-ctx.Done():
		}
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				return 0, err
			}
			return exit.ExitCode(), nil
		}
		return 0, nil
	case <-ctx.Done():
		return 0, stop(cmd.Process.Pid, done, ErrCanceled)
	case <-timer.C:
		return 0, stop(cmd.Process.Pid, done, ErrTimeout)
	case err := <-writes:
		return 0, stop(cmd.Process.Pid, done, err)
	}
}
