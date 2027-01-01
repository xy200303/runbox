// Package proc runs commands, interpreter sessions, and interactive PTYs.
package proc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

var (
	ErrCanceled = errors.New("request canceled")
	ErrTimeout  = errors.New("command timed out")
)

// Spec describes a single process. UID zero keeps the current credentials
// on platforms where per-identity execution is unavailable.
type Spec struct {
	SharedGID      uint32
	UID            int
	Dir            string
	Command        string
	Timeout        time.Duration
	MaxStdout      int
	PipIndex       string
	NpmRegistry    string
	Secrets        map[string]string
	Tool           string
	Args           []string
	Input          io.Reader
	Stdout, Stderr io.Writer
}

// Result keeps the process streams separate until the caller formats them.
type Result struct {
	ExitCode          int
	Combined          string
	Stdout            string
	Stderr            string
	Duration          time.Duration
	TerminationReason string
	OOMKilled         bool
}

type TerminalInput struct {
	Data       string
	Cols, Rows uint16
}

// Run executes a command in its own process group on Linux. Nonzero exit
// codes are returned in Result, including signal exits and structured termination reasons.
func Run(ctx context.Context, spec Spec) (*Result, error) {
	scrubber := NewSecretScrubber(spec.Secrets)
	previewLimit := spec.MaxStdout
	if spec.Stdout != nil || spec.Stderr != nil {
		// Streaming and spooled callers do not use this copy for the result;
		// keep a small preview for exit classification only.
		previewLimit = min(previewLimit, 64<<10)
	}
	stdout := newCappedBuffer(previewLimit)
	stderr := newCappedBuffer(previewLimit)
	cmd := commandFor(spec.UID, spec.UID > 0, spec.Dir, spec.Command, spec.mirrorEnv())
	applySharedGID(cmd, spec.SharedGID)
	if spec.Tool != "" {
		tool := exec.Command(spec.Tool, spec.Args...)
		tool.Dir, tool.Env, tool.SysProcAttr = cmd.Dir, cmd.Env, cmd.SysProcAttr
		cmd = tool
	}
	cmd.Stdin = spec.Input
	cmd.WaitDelay = 5 * time.Second
	stdoutDest := io.Writer(stdout)
	if spec.Stdout != nil {
		stdoutDest = io.MultiWriter(spec.Stdout, stdout)
	}
	stderrDest := io.Writer(stderr)
	if spec.Stderr != nil {
		stderrDest = io.MultiWriter(spec.Stderr, stderr)
	}
	cmd.Stdout = scrubber.WrapWriter(stdoutDest)
	cmd.Stderr = scrubber.WrapWriter(stderrDest)
	if ctx.Err() != nil {
		return nil, ErrCanceled
	}
	before := readCgroupCounters()
	started := time.Now()
	if err := cmd.Start(); err != nil {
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
	after := readCgroupCounters()
	outcome := &Result{Duration: time.Since(started)}
	var first, second string
	var n, m int64
	rawFirst, totalN := stdout.captured()
	first = scrubber.Scrub(rawFirst)
	n = max(int64(len(first)), totalN-int64(len(rawFirst)-len(first)))
	outcome.Stdout = preview(first, n, stdout.limit)
	rawSecond, totalM := stderr.captured()
	second = scrubber.Scrub(rawSecond)
	m = max(int64(len(second)), totalM-int64(len(rawSecond)-len(second)))
	outcome.Stderr = preview(second, m, stderr.limit)
	switch {
	case n == 0:
		outcome.Combined = outcome.Stderr
	case m == 0:
		outcome.Combined = outcome.Stdout
	default:
		outcome.Combined = preview(first+"\n"+second, n+1+m, stdout.limit)
	}
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			outcome.ExitCode = exitErr.ExitCode()
			if wasKilledBySIGKILL(exitErr) && outcome.ExitCode <= 0 {
				outcome.ExitCode = 137
			}
			classifyExitReason(outcome, exitErr, before, after)
			return outcome, nil
		}
		return nil, fmt.Errorf("run command: %w", runErr)
	}
	return outcome, nil
}

func classifyExitReason(outcome *Result, exitErr *exec.ExitError, before, after cgroupCounters) {
	if before.hasOOM && after.hasOOM && after.oomKill > before.oomKill {
		outcome.TerminationReason = sandbox.TerminationOOMKilled
		outcome.OOMKilled = true
		return
	}
	if before.hasPIDs && after.hasPIDs && after.pidsMax > before.pidsMax && outcome.ExitCode != 0 {
		outcome.TerminationReason = sandbox.TerminationPIDsLimit
		return
	}
	lower := strings.ToLower(outcome.Combined)
	if wasKilledBySIGKILL(exitErr) && (strings.Contains(lower, "killed") || outcome.Combined == "") && before.hasOOM && after.oomKill > 0 {
		outcome.TerminationReason = sandbox.TerminationOOMKilled
		outcome.OOMKilled = true
		return
	}
	if outcome.ExitCode != 0 {
		switch {
		case strings.Contains(lower, "resource temporarily unavailable") &&
			(strings.Contains(lower, "fork") || strings.Contains(lower, "new thread") || strings.Contains(lower, "pthread_create")),
			strings.Contains(lower, "can't start new thread"):
			outcome.TerminationReason = sandbox.TerminationPIDsLimit
		case strings.Contains(lower, "javascript heap out of memory"),
			strings.Contains(lower, "fatal error: runtime: out of memory"),
			strings.Contains(lower, "memoryerror"):
			outcome.TerminationReason = sandbox.TerminationOOMKilled
			outcome.OOMKilled = true
		}
	}
}

func stop(pid int, done <-chan error, cause error) error {
	killErr := killProcessTree(pid)
	waitForExit(done)
	if killErr != nil {
		return fmt.Errorf("%w; failed to kill command: %v", cause, killErr)
	}
	return cause
}

func waitForExit(done <-chan error) {
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
}
