// Package executor runs commands and manages their process lifetime.
package executor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"time"

	"github.com/xy200303/runbox/internal/resource"
)

var (
	ErrCanceled = errors.New("request canceled")
	ErrTimeout  = errors.New("command timed out")
)

// Spec describes a single process. UID zero keeps the current credentials
// on platforms where per-identity execution is unavailable.
type Spec struct {
	Group       string
	UID         int
	Dir         string
	Command     string
	Timeout     time.Duration
	MaxStdout   int
	PipIndex    string
	NpmRegistry string
	// Tool and Args are supplied only by trusted runner methods. User
	// commands always go through the normal shell entry point.
	Tool           string
	Args           []string
	Input          io.Reader
	Stdout, Stderr io.Writer
}

// Result keeps the process streams separate until the caller formats them.
type Result struct {
	ExitCode int
	Combined string
	Stdout   string
	Stderr   string
	Duration time.Duration
}

type TerminalInput struct {
	Data       string
	Cols, Rows uint16
}

// Run executes a command in its own process group on Linux. Nonzero exit
// codes are returned in Result, including signal exits.
func Run(ctx context.Context, spec Spec) (*Result, error) {
	var stdout, stderr *cappedBuffer
	cmd := commandFor(spec.UID, spec.UID > 0, spec.Dir, spec.Command, spec.mirrorEnv())
	if spec.Tool != "" {
		tool := exec.Command(spec.Tool, spec.Args...)
		tool.Dir, tool.Env, tool.SysProcAttr = cmd.Dir, cmd.Env, cmd.SysProcAttr
		cmd = tool
	}
	cmd.Stdin = spec.Input
	// If a daemonized grandchild keeps the output pipe open after the process
	// group is killed, stop waiting and let Wait return.
	cmd.WaitDelay = 5 * time.Second
	// A streaming caller already owns the destination. Capture only the
	// streams that are needed in the synchronous result.
	cmd.Stdout, cmd.Stderr = spec.Stdout, spec.Stderr
	if cmd.Stdout == nil {
		stdout = newCappedBuffer(spec.MaxStdout)
		cmd.Stdout = stdout
	}
	if cmd.Stderr == nil {
		stderr = newCappedBuffer(spec.MaxStdout)
		cmd.Stderr = stderr
	}
	if ctx.Err() != nil {
		return nil, ErrCanceled
	}
	started := time.Now()
	releaseGroup, err := resource.BindGroup(cmd, spec.Group)
	if err != nil {
		return nil, err
	}
	err = cmd.Start()
	releaseGroup()
	if err != nil {
		return nil, fmt.Errorf("start command: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(spec.Timeout)
	defer timer.Stop()

	var runErr error
	select {
	case runErr = <-done:
	case <-ctx.Done():
		return nil, stop(cmd.Process.Pid, done, ErrCanceled)
	case <-timer.C:
		return nil, stop(cmd.Process.Pid, done, fmt.Errorf("%w after %s", ErrTimeout, spec.Timeout))
	}
	outcome := &Result{Duration: time.Since(started)}
	var first, second string
	var n, m int64
	if stdout != nil {
		first, n = stdout.captured()
		outcome.Stdout = preview(first, n, stdout.limit)
	}
	if stderr != nil {
		second, m = stderr.captured()
		outcome.Stderr = preview(second, m, stderr.limit)
	}
	switch {
	case n == 0:
		outcome.Combined = outcome.Stderr
	case m == 0:
		outcome.Combined = outcome.Stdout
	default:
		outcome.Combined = preview(first+"\n"+second, n+m+1, stdout.limit)
	}
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			outcome.ExitCode = exitErr.ExitCode()
			return outcome, nil
		}
		return nil, fmt.Errorf("run command: %w", runErr)
	}
	return outcome, nil
}

// stop always waits for the child to release its pipes, even on cancellation.
func stop(pid int, done <-chan error, cause error) error {
	killErr := killProcessTree(pid)
	waitForExit(done)
	if killErr != nil {
		return fmt.Errorf("%w; failed to kill command: %v", cause, killErr)
	}
	return cause
}

// waitForExit gives the killed process tree a moment to release the output
// pipes. On platforms without process groups a grandchild can keep the pipe
// open; blocking forever would leak a request goroutine.
func waitForExit(done <-chan error) {
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
}
