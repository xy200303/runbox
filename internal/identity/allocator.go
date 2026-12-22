package identity

import (
	"time"

	"github.com/xy200303/runbox/internal/store"
	"github.com/xy200303/runbox/sdk/go"
)

type allocation struct {
	ready chan struct{}
	uid   int
	err   error
}

// Assign reserves a UID only after its mapping has been persisted.
func (r *Registry) Assign(caller Caller) (int, error) {
	key := caller.Key()
	if key == "" {
		return 0, sandbox.BadRequest("invalid identity")
	}
	r.mu.Lock()
	if uid, ok := r.userUID[key]; ok {
		r.mu.Unlock()
		return uid, nil
	}
	if a := r.pending[key]; a != nil {
		r.mu.Unlock()
		<-a.ready
		return a.uid, a.err
	}
	var uid int
	select {
	case uid = <-r.uidPool:
	default:
		r.mu.Unlock()
		return 0, sandbox.Conflict("uid_exhausted", "identity capacity exhausted")
	}
	a := &allocation{ready: make(chan struct{})}
	r.pending[key] = a
	r.mu.Unlock()

	// Persistence can stall. Existing identities and other first-time callers
	// must remain independent of this database round trip.
	err := r.store.Create(store.FromSandbox(caller.id, uid, key))
	if err != nil {
		r.log.Error("persist identity failed", "error", err)
	}
	r.mu.Lock()
	if err != nil {
		r.uidPool <- uid
		a.err = sandbox.Internal("cannot allocate identity")
	} else {
		a.uid = uid
		r.userUID[key] = uid
		r.seen[key] = time.Now().UTC()
	}
	delete(r.pending, key)
	close(a.ready)
	r.mu.Unlock()
	return a.uid, a.err
}

// Release returns an identity's UID to the pool after cleanup. The caller
// has reserved the idle identity for removal before calling Release.
func (r *Registry) Release(key string, reap func(int) error) error {
	// The idle identity is reserved. Avoid blocking unrelated identities
	// while draining a process group or removing a large tree.
	uid, ok := r.Lookup(key)
	if !ok {
		return nil
	}
	if err := reap(uid); err != nil {
		// Keep the mapping: reusing this UID while its processes still run
		// would hand them the next identity's workspace.
		r.log.Warn("cannot reap identity processes; keeping its UID", "key", key, "uid", uid, "error", err.Error())
		return err
	}
	if err := r.store.Delete(key); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.userUID, key)
	delete(r.dirty, key)
	delete(r.seen, key)

	r.uidPool <- uid
	return nil
}

// Lookup returns an existing mapping without allocating a UID.
func (r *Registry) Lookup(key string) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	uid, ok := r.userUID[key]
	return uid, ok
}
