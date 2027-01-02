package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/executor/proc"
	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/caller"
	"github.com/xy200303/runbox/internal/shared/workspace/fileops"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type execution struct {
	group, namespace string
	budget           admission.Budget
	upload           int64
	key              string
	spec             proc.Spec
	wait             time.Duration
	release          func()
}

func (s *Service) reserve(ctx context.Context, id sandbox.Identity, command string, timeout time.Duration) (*execution, error) {
	c, err := caller.ResolveContext(ctx, id)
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
	if int64(len(command)) > s.opts.MaxCommandBytes {
		return nil, sandbox.BadRequest(fmt.Sprintf("command exceeds the %d byte limit", s.opts.MaxCommandBytes))
	}

	use, err := s.acquire(ctx, c, true)
	if err != nil {
		return nil, err
	}
	view, err := s.files.View(use.dir)
	if err == nil {
		err = view.Project(use.dir, use.uid)
	}
	if err != nil {
		use.release()
		return nil, err
	}
	if timeout <= 0 {
		if sp, ok := s.resolveSpace(ctx, c.Group(), c.Namespace()); ok && sp.DefaultTimeoutSeconds > 0 {
			timeout = time.Duration(sp.DefaultTimeoutSeconds) * time.Second
		} else {
			timeout = s.opts.DefaultTimeout
		}
	}
	if s.opts.MaxTimeout > 0 && timeout > s.opts.MaxTimeout {
		timeout = s.opts.MaxTimeout
	}
	if limit := use.budget.TimeoutSeconds; limit > 0 {
		timeout = min(timeout, time.Duration(limit)*time.Second)
	}
	return &execution{
		group: c.EffectiveGroup(), namespace: c.Namespace(),
		budget: use.budget,
		upload: use.budget.Upload(s.opts.MaxUploadBytes),
		key:    c.Key(),
		wait:   use.wait,
		spec: proc.Spec{
			UID:         use.uid,
			SharedGID:   view.GID,
			Dir:         use.dir,
			Command:     command,
			Timeout:     timeout,
			MaxStdout:   use.budget.Stdout(s.opts.MaxStdoutBytes),
			PipIndex:    s.opts.PipIndex,
			NpmRegistry: s.opts.NpmRegistry,
		},
		release: use.release,
	}, nil
}

func commandTimeout(seconds int) (time.Duration, error) {
	if seconds < 0 || int64(seconds) > int64((1<<63-1)/time.Second) {
		return 0, sandbox.BadRequest("invalid timeout_seconds")
	}
	return time.Duration(seconds) * time.Second, nil
}

func (s *Service) Exec(ctx context.Context, id sandbox.Identity, command string, timeout time.Duration) (*sandbox.Result, error) {
	return s.execute(ctx, id, command, timeout, false, nil, nil, nil, outputOptions{}, false)
}

func (s *Service) RunCommand(ctx context.Context, id sandbox.Identity, req sandbox.Command, stdout, stderr io.Writer) (*sandbox.Result, error) {
	if err := proc.ValidateSecrets(req.Secrets); err != nil {
		return nil, err
	}
	timeout, err := commandTimeout(req.TimeoutSeconds)
	if err != nil {
		return nil, err
	}
	opts, capture, err := normalizeOutputOptions(req.MaxOutputLines, req.MaxOutputTokens, req.OutputLog)
	if err != nil {
		return nil, err
	}
	return s.execute(ctx, id, req.Command, timeout, req.SkipOutputs, req.Secrets, stdout, stderr, opts, capture)
}

func (s *Service) execute(ctx context.Context, id sandbox.Identity, command string, timeout time.Duration, skipOutputs bool, secrets map[string]string, stdout, stderr io.Writer, opts outputOptions, captureOutput bool) (*sandbox.Result, error) {
	run, err := s.reserve(ctx, id, command, timeout)
	if err != nil {
		return nil, err
	}
	defer run.release()
	var snapshot *fileops.Handle
	if !skipOutputs {
		snapshot, err = s.files.Start(ctx, run.spec.Dir, run.spec.UID, fileops.Request{Op: fileops.Outputs, Limit: s.opts.MaxOutputBytes, MaxFiles: s.opts.MaxOutputFiles}, nil)
		if err != nil {
			return nil, err
		}
		defer snapshot.Close()
	}
	run.spec.Secrets = secrets
	var capture *outputCapture
	if captureOutput {
		capture = newOutputCapture(run.spec.MaxStdout, opts, "exec", stdout != nil || stderr != nil, s.maxLogBytes(), stdout, stderr)
		run.spec.Stdout = capture.stdoutWriter()
		run.spec.Stderr = capture.stderrWriter()
	} else {
		run.spec.Stdout, run.spec.Stderr = stdout, stderr
	}
	started := time.Now()
	outcome, err := proc.Run(ctx, run.spec)
	s.record(run, "command", started, outcome, err)
	var info outputResult
	var captureErr error
	if capture != nil {
		info, captureErr = s.finishOutputCapture(ctx, capture, run.spec.Dir, run.spec.UID)
		if captureErr != nil {
			s.log.Error("save output log failed", "error", captureErr)
		}
	}
	if err != nil {
		execErr := executionError(err)
		if capture != nil {
			execErr = withOutputResult(execErr, info)
		}
		return nil, execErr
	}
	if captureErr != nil {
		return nil, withOutputResult(sandbox.Internal("save output log: "+captureErr.Error()), info)
	}
	files := []sandbox.Output{}
	if snapshot != nil {
		files, err = snapshot.Collect()
		if err != nil {
			if capture != nil {
				err = withOutputResult(err, info)
			}
			return nil, err
		}
	}
	result := &sandbox.Result{
		ExitCode:          outcome.ExitCode,
		Stdout:            outcome.Combined,
		Files:             files,
		DurationMS:        outcome.Duration.Milliseconds(),
		QueueMS:           run.wait.Milliseconds(),
		TerminationReason: outcome.TerminationReason,
		OOMKilled:         outcome.OOMKilled,
	}
	if capture != nil {
		info.apply(result, stdout != nil || stderr != nil)
	}
	return result, nil
}

func (s *Service) ApplyPatch(ctx context.Context, id sandbox.Identity, request sandbox.PatchRequest) (sandbox.PatchResult, error) {
	var out sandbox.PatchResult
	if strings.TrimSpace(request.Diff) == "" || strings.ContainsRune(request.Diff, 0) {
		return out, sandbox.BadRequest("expected a unified diff")
	}
	if int64(len(request.Diff)) > min(s.opts.MaxUploadBytes, 4<<20) {
		return out, sandbox.TooLarge("patch is too large")
	}
	run, err := s.reserve(ctx, id, "git apply", 0)
	if err != nil {
		return out, err
	}
	defer run.release()
	if int64(len(request.Diff)) > run.upload {
		return out, sandbox.TooLarge("patch exceeds upload policy")
	}
	args := []string{"apply", "--whitespace=nowarn"}
	if request.Check {
		args = append(args, "--check")
	}
	run.spec.Tool, run.spec.Args, run.spec.Input = "git", append(args, "-"), strings.NewReader(request.Diff)
	result, err := proc.Run(ctx, run.spec)
	if err != nil {
		return out, executionError(err)
	}
	if result.ExitCode != 0 {
		return out, sandbox.Conflict("patch_failed", strings.TrimSpace(result.Stderr))
	}
	out.Applied = !request.Check
	return out, nil
}

func (s *Service) Terminal(ctx context.Context, id sandbox.Identity, start sandbox.Event, input <-chan proc.TerminalInput, ready func() error, output io.Writer) (sandbox.Result, error) {
	var result sandbox.Result
	if runtime.GOOS != "linux" {
		return result, sandbox.NewError(501, "unsupported", "interactive terminals require Linux")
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
		return result, err
	}
	opts, captureOutput, err := normalizeOutputOptions(start.MaxOutputLines, start.MaxOutputTokens, start.OutputLog)
	if err != nil {
		return result, err
	}
	run, err := s.reserve(ctx, id, start.Command, timeout)
	if err != nil {
		return result, err
	}
	defer run.release()
	session, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.work.ctx, cancel)()
	var capture *outputCapture
	if captureOutput || start.LogOnOverflow {
		capture = newTerminalCapture(run.spec.MaxStdout, opts, start.LogOnOverflow, s.maxLogBytes(), output)
		output = capture.stdoutWriter()
	}
	started := time.Now()
	code, err := proc.RunTerminal(session, run.spec, start.Cols, start.Rows, input, ready, output)
	s.record(run, "terminal", started, &proc.Result{ExitCode: code}, err)
	result = sandbox.Result{ExitCode: code, Files: []sandbox.Output{}}
	if err != nil {
		err = executionError(err)
	}
	if capture != nil {
		info, saveErr := s.finishOutputCapture(ctx, capture, run.spec.Dir, run.spec.UID)
		if err == nil && saveErr != nil {
			err = sandbox.Internal("save output log: " + saveErr.Error())
		}
		if err != nil {
			return result, withOutputResult(err, info)
		}
		info.apply(&result, true)
		result.OutputPreview = info.Preview
	}
	return result, err
}

func executionError(err error) error {
	switch {
	case errors.Is(err, proc.ErrCanceled):
		return sandbox.NewError(408, "canceled", err.Error())
	case errors.Is(err, proc.ErrTimeout):
		return sandbox.Conflict("timeout", err.Error())
	default:
		return sandbox.Internal(err.Error())
	}
}

func (s *Service) record(run *execution, kind string, started time.Time, res *proc.Result, err error) {
	e := sandbox.Execution{IdentityHash: run.key, Group: run.group, Namespace: run.namespace, Kind: kind, FinishedAt: time.Now().UTC(), DurationMS: time.Since(started).Milliseconds()}
	switch {
	case errors.Is(err, proc.ErrTimeout):
		e.Reason = sandbox.TerminationTimeout
	case errors.Is(err, proc.ErrCanceled):
		e.Reason = sandbox.TerminationCanceled
	case err != nil || res == nil:
		e.Reason = "execution_error"
	default:
		code := res.ExitCode
		e.ExitCode = &code
		e.Reason = res.TerminationReason
		if e.Reason == "" && code != 0 {
			e.Reason = "exit_code"
		}
	}
	s.history.Record(e)
}
