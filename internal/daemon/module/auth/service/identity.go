package service

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	"github.com/xy200303/runbox/internal/shared/caller"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// IdentityStore defines persistence operations for identity -> UID mappings.
type IdentityStore interface {
	AllIdentities() ([]contract.IdentityRecord, error)
	CreateIdentity(rec contract.IdentityRecord) error
	DeleteIdentity(key string) error
	GetIdentity(ctx context.Context, key string) (contract.IdentityRecord, error)
	TouchIdentities(changed map[string]time.Time) error
	NamespaceCounts(ctx context.Context, scope []string) ([]contract.NamespaceCount, error)
	NamespaceCountsScoped(ctx context.Context, groups []string, namespaces []string) ([]contract.NamespaceCount, error)
	IdentityPage(ctx context.Context, scope []string, after string, limit int) ([]contract.IdentityRecord, error)
	IdentityPageScoped(ctx context.Context, groups []string, namespaces []string, after string, limit int) ([]contract.IdentityRecord, error)
	GroupCounts(ctx context.Context) (map[string]int, error)
	HasTokensTable(ctx context.Context) bool
	Close() error
}

type allocation struct {
	ready chan struct{}
	uid   int
	err   error
}

// Registry manages persisted identity -> UID mappings and asynchronous activity flushes.
type Registry struct {
	store         IdentityStore
	ownsStore     bool
	log           *slog.Logger
	min, max      int
	mu            sync.Mutex
	uidPool       chan int
	userUID       map[string]int
	userDir       map[string]string
	userGroup     map[string]string
	userNamespace map[string]string
	pending       map[string]*allocation
	seen          map[string]time.Time
	dirty         map[string]time.Time
	stop          chan struct{}
	done          chan struct{}
	once          sync.Once
	closeErr      error
}

func RestoreRegistry(st IdentityStore, ownsStore bool, minUID, maxUID int, log *slog.Logger) (*Registry, error) {
	if minUID < 1 || maxUID <= minUID || maxUID-minUID > 100000 {
		return nil, fmt.Errorf("invalid UID range %d..%d", minUID, maxUID)
	}
	if log == nil {
		log = slog.Default()
	}
	r := &Registry{
		store:         st,
		ownsStore:     ownsStore,
		log:           log,
		min:           minUID,
		max:           maxUID,
		uidPool:       make(chan int, maxUID-minUID),
		userUID:       make(map[string]int),
		userDir:       make(map[string]string),
		userGroup:     make(map[string]string),
		userNamespace: make(map[string]string),
		pending:       make(map[string]*allocation),
		seen:          map[string]time.Time{},
		dirty:         map[string]time.Time{},
		stop:          make(chan struct{}),
		done:          make(chan struct{}),
	}
	if err := r.loadUIDMappings(); err != nil {
		if ownsStore {
			_ = st.Close()
		}
		return nil, err
	}
	go r.flushLoop()
	return r, nil
}

func (r *Registry) Close() error {
	r.once.Do(func() {
		close(r.stop)
		<-r.done
		if r.ownsStore {
			r.closeErr = r.store.Close()
		}
	})
	return r.closeErr
}

func (r *Registry) loadUIDMappings() error {
	identities, err := r.store.AllIdentities()
	if err != nil {
		return fmt.Errorf("load identities: %w", err)
	}
	used := make(map[int]bool, r.max-r.min)
	for _, item := range identities {
		if !sandbox.ValidKey(item.Key) {
			return fmt.Errorf("invalid identity key in state database")
		}
		uid := int(item.UID)
		if uid < r.min || uid >= r.max {
			return fmt.Errorf("identity %s has UID %d outside the configured range %d..%d", item.Key, uid, r.min, r.max)
		}
		if used[uid] {
			return fmt.Errorf("duplicate UID %d in state database", uid)
		}
		used[uid] = true
		r.userUID[item.Key] = uid
		if item.WorkspaceDir != "" {
			r.userDir[item.Key] = item.WorkspaceDir
		}
		grp := item.Group
		if grp == "" {
			grp = contract.DefaultGroup
		}
		r.userGroup[item.Key] = grp
		if item.Namespace != nil && *item.Namespace != "" {
			r.userNamespace[item.Key] = *item.Namespace
		}
		r.seen[item.Key] = item.LastSeenAt
	}
	for uid := r.min; uid < r.max; uid++ {
		if !used[uid] {
			r.uidPool <- uid
		}
	}
	return nil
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
	if err := r.store.TouchIdentities(changed); err != nil {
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

func (r *Registry) Assign(c caller.Caller) (int, error) {
	key := c.Key()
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

	now := time.Now().UTC()
	var nsPtr *string
	if ns := c.Namespace(); ns != "" {
		nsCopy := ns
		nsPtr = &nsCopy
	}
	grp := c.EffectiveGroup()
	err := r.store.CreateIdentity(contract.IdentityRecord{
		Key:          key,
		Group:        grp,
		Namespace:    nsPtr,
		WorkspaceDir: c.WorkspaceDir(),
		UID:          int64(uid),
		CreatedAt:    now,
		LastSeenAt:   now,
	})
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
		if c.WorkspaceDir() != "" {
			r.userDir[key] = c.WorkspaceDir()
		}
		r.userGroup[key] = grp
		if c.Namespace() != "" {
			r.userNamespace[key] = c.Namespace()
		}
		r.seen[key] = now
	}
	delete(r.pending, key)
	close(a.ready)
	r.mu.Unlock()
	return a.uid, a.err
}

func (r *Registry) Release(key string, reap func(int) error) error {
	uid, ok := r.Lookup(key)
	if !ok {
		return nil
	}
	if err := reap(uid); err != nil {
		r.log.Warn("cannot reap identity processes; keeping its UID", "key", key, "uid", uid, "error", err.Error())
		return err
	}
	if err := r.store.DeleteIdentity(key); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.userUID, key)
	delete(r.userDir, key)
	delete(r.userGroup, key)
	delete(r.userNamespace, key)
	delete(r.dirty, key)
	delete(r.seen, key)
	r.uidPool <- uid
	return nil
}

func (r *Registry) Lookup(key string) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	uid, ok := r.userUID[key]
	return uid, ok
}

func (r *Registry) LookupDir(key string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.userDir[key]
}

func (r *Registry) LookupGroup(key string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	grp := r.userGroup[key]
	if grp == "" {
		return contract.DefaultGroup
	}
	return grp
}

func (r *Registry) LookupNamespace(key string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.userNamespace[key]
}

func (r *Registry) CustomWorkspaces() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]int, len(r.userDir))
	for k := range r.userDir {
		if uid, ok := r.userUID[k]; ok {
			out[k] = uid
		}
	}
	return out
}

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

func (r *Registry) AllIdentities() ([]contract.IdentityRecord, error) {
	return r.store.AllIdentities()
}

func (r *Registry) GetIdentity(ctx context.Context, key string) (contract.IdentityRecord, error) {
	return r.store.GetIdentity(ctx, key)
}

func (r *Registry) NamespaceCounts(ctx context.Context, scope []string) ([]contract.NamespaceCount, error) {
	return r.store.NamespaceCounts(ctx, scope)
}

func (r *Registry) NamespaceCountsScoped(ctx context.Context, groups []string, namespaces []string) ([]contract.NamespaceCount, error) {
	return r.store.NamespaceCountsScoped(ctx, groups, namespaces)
}

func (r *Registry) IdentityPage(ctx context.Context, scope []string, after string, limit int) ([]contract.IdentityRecord, error) {
	return r.store.IdentityPage(ctx, scope, after, limit)
}

func (r *Registry) IdentityPageScoped(ctx context.Context, groups []string, namespaces []string, after string, limit int) ([]contract.IdentityRecord, error) {
	return r.store.IdentityPageScoped(ctx, groups, namespaces, after, limit)
}

func (r *Registry) GroupCounts(ctx context.Context) (map[string]int, error) {
	return r.store.GroupCounts(ctx)
}

func (r *Registry) HasTokensTable(ctx context.Context) bool {
	return r.store.HasTokensTable(ctx)
}
