package identity

import (
	"fmt"
	"log/slog"
	"sync"

	"github.com/xy200303/runbox/internal/store"
)

// Registry owns the state database and its in-memory UID assignments.
type Registry struct {
	store    *store.Store
	log      *slog.Logger
	min, max int
	mu       sync.Mutex
	uidPool  chan int
	userUID  map[string]int
}

// Open restores UID assignments before any new callers can be admitted.
func Open(path string, minUID, maxUID int, log *slog.Logger) (*Registry, error) {
	if minUID < 1 || maxUID <= minUID || maxUID-minUID > 100000 {
		return nil, fmt.Errorf("invalid UID range %d..%d", minUID, maxUID)
	}
	st, err := store.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open state store: %w", err)
	}
	r := &Registry{
		store: st, log: log, min: minUID, max: maxUID,
		uidPool: make(chan int, maxUID-minUID), userUID: make(map[string]int),
	}
	if err := r.loadUIDMappings(); err != nil {
		_ = st.Close()
		return nil, err
	}
	return r, nil
}

func (r *Registry) Close() error { return r.store.Close() }

// Touch records successful workspace preparation. A metadata update failure
// does not invalidate an already persisted UID.
func (r *Registry) Touch(key string) {
	if err := r.store.Touch(key); err != nil {
		r.log.Warn("cannot update identity metadata", "key", key, "error", err)
	}
}

// loadUIDMappings restores persisted identity -> UID assignments and fills
// the free pool. Without this, a restart could hand the same identity a
// different UID while its files still belong to the old one.
func (r *Registry) loadUIDMappings() error {
	identities, err := r.store.All()
	if err != nil {
		return fmt.Errorf("load identities: %w", err)
	}
	used := make(map[int]bool, r.max-r.min)
	for _, identity := range identities {
		uid := int(identity.UID)
		if uid < r.min || uid >= r.max {
			return fmt.Errorf("identity %s has UID %d outside the configured range %d..%d; fix the state database or widen RUNBOX_UID_MIN/RUNBOX_UID_MAX", identity.Key, uid, r.min, r.max)
		}
		if used[uid] {
			return fmt.Errorf("duplicate UID %d in state database", uid)
		}
		used[uid] = true
		r.userUID[identity.Key] = uid
	}
	for uid := r.min; uid < r.max; uid++ {
		if !used[uid] {
			r.uidPool <- uid
		}
	}
	return nil
}
