package runner

import (
	"context"
	"time"

	"github.com/xy200303/runbox/internal/identity"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/sdk/go"
)

// Only the first creator initializes a directory. Existing requests share a
// completed entry and never hold a mutex across process or file operations.
type workspaceRoot struct {
	ready chan struct{}
	uid   int
	err   error
}

type access struct {
	group   string
	budget  resource.Budget
	dir     string
	uid     int
	wait    time.Duration
	release func()
}

func (r *Runner) acquire(ctx context.Context, caller identity.Caller, create bool) (access, error) {
	key := caller.Key()
	permit, err := r.settings.Admission().AcquireFor(ctx, key, caller.Namespace())
	if err != nil {
		return access{}, err
	}
	if !r.work.pin(key) {
		permit.Release()
		return access{}, sandbox.Conflict("busy", "workspace is being removed or runner is shutting down")
	}
	if !create {
		if _, ok := r.roots.Load(key); !ok {
			r.work.unpin(key)
			permit.Release()
			return access{}, sandbox.NotFound("workspace not found")
		}
	}
	group, err := r.groups.Prepare(key, permit.Budget.Kernel)
	if err != nil {
		r.work.unpin(key)
		permit.Release()
		return access{}, err
	}
	uid, err := r.rootUID(ctx, caller, create, group)
	if err != nil {
		r.work.unpin(key)
		permit.Release()
		return access{}, err
	}
	return access{group: group, budget: permit.Budget, dir: r.workspace(key), uid: uid, wait: permit.Wait, release: func() {
		r.identities.Touch(key)
		r.work.unpin(key)
		permit.Release()
	}}, nil
}

func (r *Runner) rootUID(ctx context.Context, caller identity.Caller, create bool, group string) (int, error) {
	key := caller.Key()
	value, loaded := r.roots.Load(key)
	if !loaded {
		if !create {
			return 0, sandbox.NotFound("workspace not found")
		}
		entry := &workspaceRoot{ready: make(chan struct{})}
		value, loaded = r.roots.LoadOrStore(key, entry)
		if !loaded {
			_, entry.uid, entry.err = r.prepare(caller, group)
			if entry.err != nil {
				r.roots.CompareAndDelete(key, entry)
			}
			close(entry.ready)
		}
	}
	entry := value.(*workspaceRoot)
	if entry.ready != nil {
		select {
		case <-ctx.Done():
			return 0, sandbox.NewError(408, "canceled", "request canceled")
		case <-entry.ready:
		}
	}
	return entry.uid, entry.err
}
