package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/executor"
	"github.com/xy200303/runbox/internal/workspace"
	"github.com/xy200303/runbox/sdk/go"
)

type execution struct {
	key     string
	spec    executor.Spec
	outputs workspace.OutputSnapshot
	release func()
}

type executionMode int

const (
	foreground executionMode = iota
	background
)

// reserve acquires one global execution slot and prepares the workspace.
// Background commands and terminals pin the UID but let the caller keep working.
func (r *Runner) reserve(ctx context.Context, id sandbox.Identity, command string, timeout time.Duration, mode executionMode) (*execution, error) {
	caller, err := resolve(ctx, id)
	if err != nil {
		return nil, err
	}
	command = strings.TrimSpace(command)
	if command == "" {
		return nil, sandbox.BadRequest("command is required")
	}
	if strings.ContainsRune(command, 0) {
		return nil, sandbox.BadRequest("command contains a NUL byte")
	}
	if int64(len(command)) > r.opts.MaxCommandBytes {
		return nil, sandbox.BadRequest(fmt.Sprintf("command exceeds the %d byte limit", r.opts.MaxCommandBytes))
	}

	lock := r.lockFor(caller.Key())
	lock.Lock()

	keep := false
	detached := mode == background
	defer func() {
		if !keep || detached {
			lock.Unlock()
		}
	}()
	if ctx.Err() != nil {
		return nil, sandbox.NewError(408, "canceled", "request canceled")
	}
	select {
	case r.sem <- struct{}{}:
		defer func() {
			if !keep {
				<-r.sem
			}
		}()
	default:
		return nil, sandbox.Conflict("busy", "runner is at capacity, try again shortly")
	}
	dir, uid, err := r.prepare(caller)
	if err != nil {
		return nil, err
	}
	outputs, err := workspace.Scan(dir, r.opts.QuotaBytes)
	if err != nil {
		return nil, err
	}
	if err := workspace.RepairOwnership(dir, uid); err != nil {
		return nil, sandbox.Internal("prepare workspace ownership: " + err.Error())
	}
	if timeout <= 0 {
		timeout = r.opts.DefaultTimeout
	}
	if r.opts.MaxTimeout > 0 && timeout > r.opts.MaxTimeout {
		timeout = r.opts.MaxTimeout
	}

	key := caller.Key()
	if detached && !r.work.pin(key) {
		return nil, sandbox.Conflict("busy", "runner is shutting down")
	}
	keep = true
	return &execution{key: key, outputs: outputs, spec: executor.Spec{
		UID: uid, Dir: dir, Command: command, Timeout: timeout, MaxStdout: r.opts.MaxStdoutBytes,
		PipIndex: r.opts.PipIndex, NpmRegistry: r.opts.NpmRegistry,
	}, release: func() {
		<-r.sem
		if detached {
			r.work.unpin(key)
		} else {
			lock.Unlock()
		}
	}}, nil
}

func commandTimeout(seconds int) (time.Duration, error) {
	if seconds < 0 || int64(seconds) > int64((1<<63-1)/time.Second) {
		return 0, sandbox.BadRequest("invalid timeout_seconds")
	}
	return time.Duration(seconds) * time.Second, nil
}

// Exec runs a command synchronously. Request cancellation stops its process group.
func (r *Runner) Exec(ctx context.Context, id sandbox.Identity, command string, timeout time.Duration) (*sandbox.Result, error) {
	return r.Stream(ctx, id, command, timeout, nil, nil)
}

func (r *Runner) Stream(ctx context.Context, id sandbox.Identity, command string, timeout time.Duration, stdout, stderr io.Writer) (*sandbox.Result, error) {
	run, err := r.reserve(ctx, id, command, timeout, foreground)
	if err != nil {
		return nil, err
	}
	defer run.release()
	run.spec.Stdout, run.spec.Stderr = stdout, stderr
	outcome, err := executor.Run(ctx, run.spec)
	if err != nil {
		return nil, executionError(err)
	}
	output := outcome.Stdout
	if outcome.Stderr != "" {
		if output != "" {
			output += "\n"
		}
		output += outcome.Stderr
	}
	return &sandbox.Result{
		ExitCode:   outcome.ExitCode,
		Stdout:     sandbox.TruncateTail(output, r.opts.MaxStdoutBytes),
		Files:      run.outputs.Collect(r.opts.MaxOutputFiles, r.opts.MaxOutputBytes),
		DurationMS: outcome.Duration.Milliseconds(),
	}, nil
}

func executionError(err error) error {
	switch {
	case errors.Is(err, executor.ErrCanceled):
		return sandbox.NewError(408, "canceled", err.Error())
	case errors.Is(err, executor.ErrTimeout):
		return sandbox.Conflict("timeout", err.Error())
	default:
		return sandbox.Internal(err.Error())
	}
}
