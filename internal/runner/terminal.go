package runner

import (
	"context"
	"io"
	"runtime"

	"github.com/xy200303/runbox/internal/executor"
	"github.com/xy200303/runbox/sdk/go"
)

func (r *Runner) Terminal(ctx context.Context, id sandbox.Identity, start sandbox.Event, input <-chan executor.TerminalInput, ready func() error, output io.Writer) (int, error) {
	if runtime.GOOS != "linux" {
		return 0, sandbox.NewError(501, "unsupported", "interactive terminals require Linux")
	}
	if start.Command == "" {
		start.Command = "exec /bin/bash --noprofile --norc -i"
	}
	if start.Cols == 0 {
		start.Cols = 100
	}
	if start.Rows == 0 {
		start.Rows = 30
	}
	timeout, err := commandTimeout(start.TimeoutSeconds)
	if err != nil {
		return 0, err
	}
	run, err := r.reserve(ctx, id, start.Command, timeout, background)
	if err != nil {
		return 0, err
	}
	defer run.release()
	session, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(r.work.ctx, cancel)()
	code, err := executor.RunTerminal(session, run.spec, start.Cols, start.Rows, input, ready, output)
	if err != nil {
		return 0, executionError(err)
	}
	return code, nil
}
