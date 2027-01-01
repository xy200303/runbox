package service

import (
	"context"
	"io"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/shared/caller"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func (s *Service) CreateSession(ctx context.Context, id sandbox.Identity, opts sandbox.SessionOptions) (sandbox.Session, error) {
	var empty sandbox.Session
	switch opts.Runtime {
	case "shell", "python", "node":
	default:
		return empty, sandbox.BadRequest("expected runtime shell, python or node")
	}
	lifetime, err := commandTimeout(opts.LifetimeSeconds)
	if err != nil {
		return empty, sandbox.BadRequest("invalid lifetime_seconds")
	}
	idle, err := commandTimeout(opts.IdleTimeoutSeconds)
	if err != nil {
		return empty, sandbox.BadRequest("invalid idle_timeout_seconds")
	}
	if lifetime == 0 {
		lifetime = s.opts.MaxTimeout
	}
	if idle == 0 {
		idle = time.Minute
	}
	run, err := s.reserve(ctx, id, opts.Runtime, lifetime)
	if err != nil {
		return empty, err
	}
	if n := run.budget.SessionLifetimeSeconds; n > 0 {
		run.spec.Timeout = min(run.spec.Timeout, time.Duration(n)*time.Second)
	}
	if n := run.budget.SessionIdleSeconds; n > 0 {
		idle = min(idle, time.Duration(n)*time.Second)
	}
	return s.sessions.Start(ctx, s.work.ctx, run.key, opts.Runtime, run.spec, min(idle, run.spec.Timeout), run.release)
}

func (s *Service) Sessions(ctx context.Context, id sandbox.Identity) ([]sandbox.Session, error) {
	c, err := caller.ResolveContext(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.sessions.List(c.Key()), nil
}

func (s *Service) Session(ctx context.Context, id sandbox.Identity, sessionID string) (sandbox.Session, error) {
	c, err := caller.ResolveContext(ctx, id)
	if err != nil {
		return sandbox.Session{}, err
	}
	return s.sessions.Get(c.Key(), sessionID)
}

func (s *Service) CloseSession(ctx context.Context, id sandbox.Identity, sessionID string) (sandbox.Session, error) {
	c, err := caller.ResolveContext(ctx, id)
	if err != nil {
		return sandbox.Session{}, err
	}
	return s.sessions.Close(ctx, c.Key(), sessionID)
}

func (s *Service) ExecSession(ctx context.Context, id sandbox.Identity, sessionID string, req sandbox.SessionCode) (sandbox.Result, error) {
	var empty sandbox.Result
	c, err := caller.ResolveContext(ctx, id)
	if err != nil {
		return empty, err
	}
	if strings.TrimSpace(req.Code) == "" || strings.ContainsRune(req.Code, 0) {
		return empty, sandbox.BadRequest("expected nonempty session code without NUL")
	}
	if int64(len(req.Code)) > s.opts.MaxCommandBytes {
		return empty, sandbox.TooLarge("session code exceeds the command limit")
	}
	timeout, err := commandTimeout(req.TimeoutSeconds)
	if err != nil {
		return empty, err
	}
	if timeout == 0 {
		timeout = s.opts.DefaultTimeout
	}
	opts, captureOutput, err := normalizeOutputOptions(req.MaxOutputLines, req.MaxOutputBytes, req.OutputLog)
	if err != nil {
		return empty, err
	}
	var capture *outputCapture
	var out io.Writer
	var dir string
	var uid int
	if captureOutput {
		var limit int
		dir, uid, limit, err = s.sessions.Target(c.Key(), sessionID)
		if err != nil {
			return empty, err
		}
		if !s.work.pin(c.Key()) {
			return empty, sandbox.Conflict("busy", "workspace is being removed or runner is shutting down")
		}
		defer s.work.unpin(c.Key())
		capture = newOutputCapture(effectiveInlineBytes(limit, opts.MaxBytes), opts, "session", false, s.maxLogBytes(), nil, nil)
		out = capture.stdoutWriter()
	}
	started := time.Now()
	result, err := s.sessions.Execute(ctx, c.Key(), sessionID, req.Code, req.Secrets, min(timeout, s.opts.MaxTimeout), out)
	if capture != nil {
		info, captureErr := s.finishOutputCapture(ctx, capture, dir, uid)
		if captureErr != nil {
			s.log.Error("save output log failed", "error", captureErr)
		}
		if err != nil {
			err = withOutputResult(err, info)
		} else if captureErr != nil {
			err = withOutputResult(sandbox.Internal("save output log: "+captureErr.Error()), info)
		} else {
			result.Stdout = info.Preview
			result.LogPath = info.LogPath
			result.OutputLines = info.OutputLines
			result.OutputBytes = info.OutputBytes
			result.OutputTruncated = info.OutputTruncated
			result.LogTruncated = info.LogTruncated
		}
	}
	e := sandbox.Execution{IdentityHash: c.Key(), Group: c.EffectiveGroup(), Namespace: c.Namespace(), Kind: "session", FinishedAt: time.Now().UTC(), DurationMS: result.DurationMS}
	if err != nil {
		// A rejected request (e.g. a missing session) never ran any code.
		api, ok := err.(*sandbox.Error)
		if !ok || (api.Code != "timeout" && api.Code != "canceled") {
			return result, err
		}
		e.Reason = api.Code
		e.DurationMS = time.Since(started).Milliseconds()
	} else {
		code := result.ExitCode
		e.ExitCode = &code
		if code != 0 {
			e.Reason = "exit_code"
		}
	}
	s.history.Record(e)
	return result, err
}
