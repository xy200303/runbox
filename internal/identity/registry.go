package identity

import (
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/xy200303/runbox/internal/store"
	"github.com/xy200303/runbox/sdk/go"
)

// Registry owns the state database and its in-memory UID assignments.
type Registry struct {
	store    *store.Store
	log      *slog.Logger
	min, max int
	mu       sync.Mutex
	uidPool  chan int
	userUID  map[string]int
	pending  map[string]*allocation
	seen     map[string]time.Time
	dirty    map[string]time.Time
	stop     chan struct{}
	done     chan struct{}
	once     sync.Once
	closeErr error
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
	return Restore(st, minUID, maxUID, log)
}

// Restore takes ownership of the shared state store.
func Restore(st *store.Store, minUID, maxUID int, log *slog.Logger) (*Registry, error) {
	r := &Registry{
		seen: map[string]time.Time{}, dirty: map[string]time.Time{},
		stop: make(chan struct{}), done: make(chan struct{}),
		store: st, log: log, min: minUID, max: maxUID,
		uidPool: make(chan int, maxUID-minUID), userUID: make(map[string]int), pending: make(map[string]*allocation),
	}
	if err := r.loadUIDMappings(); err != nil {
		_ = st.Close()
		return nil, err
	}
	go r.flushLoop()
	return r, nil
}

func (r *Registry) Close() error {
	r.once.Do(func() {
		close(r.stop)
		<-r.done
		r.closeErr = r.store.Close()
	})
	return r.closeErr
}

// Reads and writes update an in-memory timestamp. Only the latest time for
// each active identity needs to reach the database in a flush interval.
func (r *Registry) Touch(key string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.userUID[key]; ok {
		now := time.Now().UTC()
		r.seen[key] = now
		r.dirty[key] = now
	}
}

func (r *Registry) LastSeen(key string) time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.seen[key]
}

func (r *Registry) IdleBefore(cutoff time.Time) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var keys []string
	for k, t := range r.seen {
		if t.Before(cutoff) {
			keys = append(keys, k)
		}
	}
	return keys
}

func (r *Registry) flushLoop() {
	defer close(r.done)
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			r.flush()
		case <-r.stop:
			r.flush()
			return
		}
	}
}

func (r *Registry) flush() {
	r.mu.Lock()
	changed := r.dirty
	r.dirty = map[string]time.Time{}
	r.mu.Unlock()
	if err := r.store.TouchBatch(changed); err != nil {
		r.log.Warn("cannot update identity timestamps", "error", err)
		r.mu.Lock()
		for key, when := range changed {
			if r.seen[key].Equal(when) {
				r.dirty[key] = when
			}
		}
		r.mu.Unlock()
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
		if !sandbox.ValidKey(identity.Key) {
			return fmt.Errorf("invalid identity key in state database")
		}
		uid := int(identity.UID)
		if uid < r.min || uid >= r.max {
			return fmt.Errorf("identity %s has UID %d outside the configured range %d..%d; fix the state database or widen RUNBOX_UID_MIN/RUNBOX_UID_MAX", identity.Key, uid, r.min, r.max)
		}
		if used[uid] {
			return fmt.Errorf("duplicate UID %d in state database", uid)
		}
		used[uid] = true
		r.userUID[identity.Key] = uid
		r.seen[identity.Key] = identity.LastSeenAt
	}
	for uid := r.min; uid < r.max; uid++ {
		if !used[uid] {
			r.uidPool <- uid
		}
	}
	return nil
}
