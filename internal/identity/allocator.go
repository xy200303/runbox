package identity

import (
	"fmt"

	"github.com/xy200303/runbox/internal/store"
	"github.com/xy200303/runbox/sdk/go"
)

// Assign reserves a UID only after its mapping has been persisted.
func (r *Registry) Assign(caller Caller) (int, error) {
	key := caller.Key()
	if key == "" {
		return 0, sandbox.BadRequest("invalid identity")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if uid, ok := r.userUID[key]; ok {
		return uid, nil
	}
	select {
	case uid := <-r.uidPool:
		if err := r.store.Create(store.FromSandbox(caller.id, uid, key)); err != nil {
			r.uidPool <- uid
			return 0, sandbox.Internal("persist identity: " + err.Error())
		}
		r.userUID[key] = uid
		return uid, nil
	default:
		return 0, sandbox.Conflict("uid_exhausted", fmt.Sprintf("no free UID in %d..%d", r.min, r.max))
	}
}

// Release returns an identity's UID to the pool after cleanup. The caller
// holds the workspace lock so no command for this identity can start.
func (r *Registry) Release(key string, reap func(int) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	uid, ok := r.userUID[key]
	if !ok {
		return nil
	}
	if err := reap(uid); err != nil {
		// Keep the mapping: reusing this UID while its processes still run
		// would hand them the next identity's workspace.
		r.log.Warn("cannot reap identity processes; keeping its UID", "key", key, "uid", uid, "error", err.Error())
		return nil
	}
	if err := r.store.Delete(key); err != nil {
		return err
	}
	delete(r.userUID, key)

	r.uidPool <- uid
	return nil
}
