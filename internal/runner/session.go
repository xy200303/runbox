package runner

import (
	"context"
	"strings"
	"time"

	"github.com/xy200303/runbox/sdk/go"
)

func (r *Runner) CreateSession(ctx context.Context, id sandbox.Identity, opts sandbox.SessionOptions) (sandbox.Session, error) {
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
		lifetime = r.opts.MaxTimeout
	}
	if idle == 0 {
		idle = time.Minute
	}
	run, err := r.reserve(ctx, id, opts.Runtime, lifetime)
	if err != nil {
		return empty, err
	}
	if n := run.budget.SessionLifetimeSeconds; n > 0 {
		run.spec.Timeout = min(run.spec.Timeout, time.Duration(n)*time.Second)
	}
	if n := run.budget.SessionIdleSeconds; n > 0 {
		idle = min(idle, time.Duration(n)*time.Second)
	}
	return r.sessions.Start(ctx, r.work.ctx, run.key, opts.Runtime, run.spec, min(idle, run.spec.Timeout), run.release)
}
func (r *Runner) Sessions(ctx context.Context, id sandbox.Identity) ([]sandbox.Session, error) {
	caller, err := resolve(ctx, id)
	if err != nil {
		return nil, err
	}
	return r.sessions.List(caller.Key()), nil
}
func (r *Runner) Session(ctx context.Context, id sandbox.Identity, sessionID string) (sandbox.Session, error) {
	caller, err := resolve(ctx, id)
	if err != nil {
		return sandbox.Session{}, err
	}
	return r.sessions.Get(caller.Key(), sessionID)
}
func (r *Runner) CloseSession(ctx context.Context, id sandbox.Identity, sessionID string) (sandbox.Session, error) {
	caller, err := resolve(ctx, id)
	if err != nil {
		return sandbox.Session{}, err
	}
	return r.sessions.Close(ctx, caller.Key(), sessionID)
}
func (r *Runner) ExecSession(ctx context.Context, id sandbox.Identity, sessionID string, req sandbox.SessionCode) (sandbox.Result, error) {
	var empty sandbox.Result
	caller, err := resolve(ctx, id)
	if err != nil {
		return empty, err
	}
	if strings.TrimSpace(req.Code) == "" || strings.ContainsRune(req.Code, 0) {
		return empty, sandbox.BadRequest("expected nonempty session code without NUL")
	}
	if int64(len(req.Code)) > r.opts.MaxCommandBytes {
		return empty, sandbox.TooLarge("session code exceeds the command limit")
	}
	timeout, err := commandTimeout(req.TimeoutSeconds)
	if err != nil {
		return empty, err
	}
	if timeout == 0 {
		timeout = r.opts.DefaultTimeout
	}
	return r.sessions.Execute(ctx, caller.Key(), sessionID, req.Code, min(timeout, r.opts.MaxTimeout))
}
