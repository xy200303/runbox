package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/executor"
	"github.com/xy200303/runbox/internal/fileops"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/sdk/go"
)

type execution struct {
	budget  resource.Budget
	upload  int64
	key     string
	spec    executor.Spec
	wait    time.Duration
	release func()
}

// reserve uses the same resource gateway as file operations.
func (r *Runner) reserve(ctx context.Context, id sandbox.Identity, command string, timeout time.Duration) (*execution, error) {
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

	use, err := r.acquire(ctx, caller, true)
	if err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = r.opts.DefaultTimeout
	}
	if r.opts.MaxTimeout > 0 && timeout > r.opts.MaxTimeout {
		timeout = r.opts.MaxTimeout
	}

	if limit := use.budget.TimeoutSeconds; limit > 0 {
		timeout = min(timeout, time.Duration(limit)*time.Second)
	}
	return &execution{budget: use.budget, upload: use.budget.Upload(r.opts.MaxUploadBytes), key: caller.Key(), wait: use.wait, spec: executor.Spec{
		Group: use.group,
		UID:   use.uid, Dir: use.dir, Command: command, Timeout: timeout, MaxStdout: use.budget.Stdout(r.opts.MaxStdoutBytes),
		PipIndex: r.opts.PipIndex, NpmRegistry: r.opts.NpmRegistry,
	}, release: use.release}, nil
}

func commandTimeout(seconds int) (time.Duration, error) {
	if seconds < 0 || int64(seconds) > int64((1<<63-1)/time.Second) {
		return 0, sandbox.BadRequest("invalid timeout_seconds")
	}
	return time.Duration(seconds) * time.Second, nil
}

// Exec runs a command synchronously. Request cancellation stops its process group.
func (r *Runner) Exec(ctx context.Context, id sandbox.Identity, command string, timeout time.Duration) (*sandbox.Result, error) {
	return r.execute(ctx, id, command, timeout, false, nil, nil)
}

// RunCommand shares admission, cancellation and timeouts for HTTP, streams and MCP.
func (r *Runner) RunCommand(ctx context.Context, id sandbox.Identity, req sandbox.Command, stdout, stderr io.Writer) (*sandbox.Result, error) {
	timeout, err := commandTimeout(req.TimeoutSeconds)
	if err != nil {
		return nil, err
	}
	return r.execute(ctx, id, req.Command, timeout, req.SkipOutputs, stdout, stderr)
}

func (r *Runner) execute(ctx context.Context, id sandbox.Identity, command string, timeout time.Duration, skipOutputs bool, stdout, stderr io.Writer) (*sandbox.Result, error) {
	run, err := r.reserve(ctx, id, command, timeout)
	if err != nil {
		return nil, err
	}
	defer run.release()
	var snapshot *fileops.Handle
	if !skipOutputs {
		snapshot, err = r.files.Start(ctx, run.spec.Dir, run.spec.UID, fileops.Request{Group: run.spec.Group, Op: fileops.Outputs, Limit: r.opts.MaxOutputBytes, MaxFiles: r.opts.MaxOutputFiles}, nil)
		if err != nil {
			return nil, err
		}
		defer snapshot.Close()
	}
	run.spec.Stdout, run.spec.Stderr = stdout, stderr
	outcome, err := executor.Run(ctx, run.spec)
	if err != nil {
		return nil, executionError(err)
	}
	files := []sandbox.Output{}
	if snapshot != nil {
		files, err = snapshot.Collect()
		if err != nil {
			return nil, err
		}
	}
	return &sandbox.Result{
		ExitCode:   outcome.ExitCode,
		Stdout:     outcome.Combined,
		Files:      files,
		DurationMS: outcome.Duration.Milliseconds(), QueueMS: run.wait.Milliseconds(),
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
