package fileops

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/xy200303/runbox/internal/shared/workspace"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// A worker never changes its working directory or credentials. Both fields
// matter because a UID can be recycled and development hosts share a UID.
type owner struct {
	gid   uint32
	group string
	dir   string
	uid   int
}

type process struct {
	key     owner
	in, out *os.File
	cancel  context.CancelFunc
	wait    func() error
}

func (p *process) shutdown() error {
	p.in.Close()
	p.out.Close()
	p.cancel()
	return p.wait()
}

type idleProcess struct {
	proc  *process
	timer *time.Timer
	since time.Time
}

type Pool struct {
	ResolveView func(string) (workspace.View, error)
	mu          sync.Mutex
	idle        map[*idleProcess]struct{}
	closed      bool
}

// Idle cache size only affects reuse. Active requests are admitted exclusively
// by the resource gateway, never by the helper pool.
const maxIdle = 8

func NewPool() *Pool {
	return &Pool{idle: make(map[*idleProcess]struct{})}
}

func (p *Pool) take(key owner) (*process, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, sandbox.Conflict("busy", "file workers are shutting down")
	}
	for entry := range p.idle {
		if entry.proc.key == key {
			delete(p.idle, entry)
			entry.timer.Stop()
			p.mu.Unlock()
			return entry.proc, nil
		}
	}
	p.mu.Unlock()
	return launch(key)
}

func (p *Pool) put(proc *process) bool {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return false
	}
	var oldest *idleProcess
	if len(p.idle) >= maxIdle {
		for idle := range p.idle {
			if oldest == nil || idle.since.Before(oldest.since) {
				oldest = idle
			}
		}
		delete(p.idle, oldest)
		oldest.timer.Stop()
	}
	entry := &idleProcess{proc: proc, since: time.Now()}
	entry.timer = time.AfterFunc(20*time.Second, func() {
		p.mu.Lock()
		if _, ok := p.idle[entry]; !ok {
			p.mu.Unlock()
			return
		}
		delete(p.idle, entry)
		p.mu.Unlock()
		_ = proc.shutdown()
	})
	p.idle[entry] = struct{}{}
	p.mu.Unlock()
	if oldest != nil {
		_ = oldest.proc.shutdown()
	}
	return true
}

// Drop runs after the identity becomes idle and is marked for removal.
func (p *Pool) Drop(dir string) {
	p.mu.Lock()
	var removed []*process
	for entry := range p.idle {
		if dir == "" || entry.proc.key.dir == dir {
			delete(p.idle, entry)
			entry.timer.Stop()
			removed = append(removed, entry.proc)
		}
	}
	p.mu.Unlock()
	for _, proc := range removed {
		_ = proc.shutdown()
	}
}

func (p *Pool) Close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.Drop("")
}
