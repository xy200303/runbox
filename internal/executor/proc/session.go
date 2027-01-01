// Package session owns live interpreter lifetimes. One process consumes
// requests in input order. No session serializes another process or identity.
package proc

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"sort"
	"sync"
	"time"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type SessionManager struct{ live sync.Map }

type call struct {
	ctx     context.Context
	code    string
	secrets map[string]string
	timeout time.Duration
	out     io.Writer
	reply   chan response
}
type response struct {
	result sandbox.Result
	err    error
}

type process struct {
	owner       string
	interpreter *Interpreter
	inbox       chan call
	cancel      context.CancelFunc
	done        chan struct{}
	idle        time.Duration
	dir         string
	uid         int
	limit       int
	mu          sync.Mutex
	view        sandbox.Session
}

func (p *process) info() sandbox.Session {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.view
}
func (p *process) status(value string) {
	p.mu.Lock()
	p.view.LastActiveAt = time.Now().UTC()
	p.view.Status = value
	p.mu.Unlock()
}

func canceled() error { return sandbox.NewError(408, "canceled", "session request canceled") }
func closed() error   { return sandbox.Conflict("session_closed", "interpreter is no longer running") }

// Start takes ownership of release, including failures during initialization.
func (m *SessionManager) Start(ctx, lifecycle context.Context, owner, language string, spec Spec, idle time.Duration, release func()) (sandbox.Session, error) {
	var empty sandbox.Session
	started := time.Now().UTC()
	lifetime, cancel := context.WithTimeout(lifecycle, spec.Timeout)
	interpreter, err := StartInterpreter(spec, language)
	if err != nil {
		cancel()
		release()
		if errors.Is(err, ErrRuntimeUnavailable) {
			return empty, sandbox.Conflict("missing_runtime", "session runtime unavailable on this node")
		}
		var api *sandbox.Error
		if errors.As(err, &api) {
			return empty, api
		}
		return empty, sandbox.NewError(503, "session_unavailable", "cannot start interpreter")
	}
	stop := context.AfterFunc(lifetime, interpreter.Close)
	startup, stopStartup := context.WithTimeout(ctx, min(spec.Timeout, 10*time.Second))
	_, err = interpreter.Run(startup, "", nil)
	stopStartup()
	if err != nil || lifetime.Err() != nil || ctx.Err() != nil {
		stop()
		cancel()
		interpreter.Close()
		release()
		if ctx.Err() != nil {
			return empty, canceled()
		}
		return empty, sandbox.NewError(503, "session_unavailable", "interpreter did not become ready")
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	id := hex.EncodeToString(nonce[:])
	view := sandbox.Session{ID: id, Runtime: language, Status: "idle", StartedAt: started, LastActiveAt: time.Now().UTC(),
		ExpiresAt: started.Add(spec.Timeout), IdleTimeoutSeconds: int((idle-1)/time.Second + 1)}
	p := &process{owner: owner, interpreter: interpreter, inbox: make(chan call), cancel: cancel, done: make(chan struct{}), idle: idle, dir: spec.Dir, uid: spec.UID, limit: spec.MaxStdout, view: view}
	m.live.Store(id, p)
	go func() {
		p.serve(lifetime)
		stop()
		cancel()
		interpreter.Close()
		p.status("closed")
		m.live.Delete(id)
		release()
		close(p.done)
	}()
	return view, nil
}

func (p *process) serve(lifetime context.Context) {
	idle := time.NewTimer(p.idle)
	defer idle.Stop()
	for {
		select {
		case <-lifetime.Done():
			return
		case <-idle.C:
			return
		case <-p.interpreter.Done():
			return
		case req := <-p.inbox:
			if req.ctx.Err() != nil {
				req.reply <- response{err: canceled()}
				continue
			}
			idle.Stop()
			p.status("running")
			ctx, cancel := context.WithTimeout(req.ctx, req.timeout)
			wrappedCode := wrapSessionSecrets(p.interpreter.language, req.code, req.secrets)
			scrubber := NewSecretScrubber(req.secrets)
			var dst io.Writer
			if req.out != nil {
				dst = scrubber.WrapWriter(req.out)
			}
			out, err := p.interpreter.Run(ctx, wrappedCode, dst)
			cancel()
			if err != nil {
				switch {
				case errors.Is(err, ErrTimeout), errors.Is(lifetime.Err(), context.DeadlineExceeded):
					err = sandbox.Conflict("timeout", "execution timed out and the session was closed")
				case errors.Is(err, ErrCanceled):
					err = canceled()
				default:
					err = closed()
				}
				req.reply <- response{err: err}
				return
			}
			p.status("idle")
			idle.Reset(p.idle)
			result := sandbox.Result{
				ExitCode:   out.ExitCode,
				Files:      []sandbox.Output{},
				DurationMS: out.Duration.Milliseconds(),
			}
			if req.out == nil {
				result.Stdout = scrubber.Scrub(out.Combined)
			}
			req.reply <- response{result: result}
		}
	}
}

func (m *SessionManager) find(owner, id string) (*process, error) {
	value, ok := m.live.Load(id)
	if !ok || value.(*process).owner != owner {
		return nil, sandbox.NotFound("session not found")
	}
	return value.(*process), nil
}
func (m *SessionManager) List(owner string) []sandbox.Session {
	out := []sandbox.Session{}
	m.live.Range(func(_, value any) bool {
		p := value.(*process)
		if p.owner == owner {
			out = append(out, p.info())
		}
		return true
	})
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	return out
}
func (m *SessionManager) Get(owner, id string) (sandbox.Session, error) {
	p, err := m.find(owner, id)
	if err != nil {
		return sandbox.Session{}, err
	}
	return p.info(), nil
}
func (m *SessionManager) Close(ctx context.Context, owner, id string) (sandbox.Session, error) {
	p, err := m.find(owner, id)
	if err != nil {
		return sandbox.Session{}, err
	}
	p.cancel()
	select {
	case <-p.done:
		return p.info(), nil
	case <-ctx.Done():
		return sandbox.Session{}, canceled()
	}
}
func (m *SessionManager) Target(owner, id string) (dir string, uid, limit int, err error) {
	p, err := m.find(owner, id)
	if err != nil {
		return "", 0, 0, err
	}
	return p.dir, p.uid, p.limit, nil
}
func (m *SessionManager) Count() int {
	n := 0
	m.live.Range(func(_, _ any) bool {
		n++
		return true
	})
	return n
}

func (m *SessionManager) CloseOwner(ctx context.Context, owner string) {
	var targets []*process
	m.live.Range(func(_, value any) bool {
		p := value.(*process)
		if p.owner == owner {
			p.cancel()
			targets = append(targets, p)
		}
		return true
	})
	for _, p := range targets {
		select {
		case <-p.done:
		case <-ctx.Done():
			return
		}
	}
}

func (m *SessionManager) Execute(ctx context.Context, owner, id, code string, secrets map[string]string, timeout time.Duration, out io.Writer) (sandbox.Result, error) {
	var empty sandbox.Result
	if err := ValidateSecrets(secrets); err != nil {
		return empty, err
	}
	p, err := m.find(owner, id)
	if err != nil {
		return empty, err
	}
	req := call{ctx: ctx, code: code, secrets: secrets, timeout: timeout, out: out, reply: make(chan response, 1)}
	select {
	case <-p.done:
		return empty, closed()
	case <-ctx.Done():
		return empty, canceled()
	case p.inbox <- req:
	}
	// The process always answers accepted calls, including on cancellation.
	result := <-req.reply
	if result.err != nil && ctx.Err() == nil {
		<-p.done
	}
	return result.result, result.err
}
