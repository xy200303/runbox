package service

import (
	"context"
	"net/http"
	"os"
	"sync"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// lockSlot never waits for a starting container while holding the table mutex.
// A waiter that lost its slot to eviction retries against the current entry.
func lockSlot(mu *sync.Mutex, table map[string]*dedicatedSlot, key string, create bool) *dedicatedSlot {
	for {
		mu.Lock()
		slot := table[key]
		if slot == nil && create {
			slot = &dedicatedSlot{}
			table[key] = slot
		}
		mu.Unlock()
		if slot == nil {
			return nil
		}
		slot.mu.Lock()
		mu.Lock()
		current := table[key] == slot
		mu.Unlock()
		if current {
			return slot
		}
		slot.mu.Unlock()
	}
}

func unlockSlot(mu *sync.Mutex, table map[string]*dedicatedSlot, key string, slot *dedicatedSlot) {
	if slot.inst.Load() == nil {
		mu.Lock()
		if table[key] == slot {
			delete(table, key)
		}
		mu.Unlock()
	}
	slot.mu.Unlock()
}

func (m *Manager) ensureSharedPool(ctx context.Context, sp SpacePoolSpec) (*instance, func(), error) {
	poolKey := sp.PoolKey
	if poolKey == "" {
		poolKey = "default"
	}
	slot := lockSlot(&m.sharedMu, m.sharedPools, poolKey, true)
	inst := slot.inst.Load()
	if inst == nil {
		mountDir := sp.SpaceRoot
		if mountDir == "" {
			mountDir = m.opts.WorkspacesDir
		}
		if err := os.MkdirAll(mountDir, 0711); err != nil {
			unlockSlot(&m.sharedMu, m.sharedPools, poolKey, slot)
			return nil, nil, err
		}
		rt := m.selectRuntime(sandbox.IsolationShared, sp.Runtime)
		var err error
		inst, err = m.spawnInstance(ctx, sandbox.IsolationShared, poolKey, "multi", "", mountDir, rt, false, sp.NetworkNone, sp.NetworkMode, "", sp.IdleTTL, m.overridesForSpace(sp))
		if err != nil {
			unlockSlot(&m.sharedMu, m.sharedPools, poolKey, slot)
			return nil, nil, err
		}
		slot.inst.Store(inst)
	}
	inst.inFlight.Add(1)
	inst.touch()
	unlockSlot(&m.sharedMu, m.sharedPools, poolKey, slot)

	release := func() {
		inst.touch()
		inst.inFlight.Add(-1)
	}
	return inst, release, nil
}

// EvictSpace recycles a business space's shared container when its configuration
// is updated or its token is revoked.
func (m *Manager) EvictSpace(ctx context.Context, spaceName string) {
	if m == nil || spaceName == "" || spaceName == "default" {
		return
	}
	poolKey := "space:" + spaceName
	slot := lockSlot(&m.sharedMu, m.sharedPools, poolKey, false)
	if slot == nil {
		return
	}
	inst := slot.inst.Swap(nil)
	unlockSlot(&m.sharedMu, m.sharedPools, poolKey, slot)
	if inst != nil {
		m.destroyInstance(ctx, inst)
	}
}

func (m *Manager) ensureDedicated(ctx context.Context, req DispatchRequest) (*instance, func(), error) {
	_ = m.evictFromShared(ctx, req.Key, req.UID, false)

	slot := lockSlot(&m.dedMu, m.dedicated, req.Key, true)
	inst := slot.inst.Load()
	if inst == nil {
		ttl := req.IdleTTL
		if ttl <= 0 {
			ttl = m.opts.PoolConfig.IdleTTL
		}
		rt := m.selectRuntime(sandbox.IsolationDedicated, req.Runtime)
		var err error
		inst, err = m.spawnInstance(ctx, sandbox.IsolationDedicated, "", "single", req.Key, req.Workspace, rt, false, req.NetworkNone, req.NetworkMode, "", ttl, m.overridesForSpace(req.Space))
		if err != nil {
			unlockSlot(&m.dedMu, m.dedicated, req.Key, slot)
			return nil, nil, err
		}
		slot.inst.Store(inst)
	}
	inst.inFlight.Add(1)
	inst.touch()
	unlockSlot(&m.dedMu, m.dedicated, req.Key, slot)

	release := func() {
		inst.touch()
		inst.inFlight.Add(-1)
	}
	return inst, release, nil
}

func (m *Manager) evictFromShared(ctx context.Context, key string, uid int, force bool) error {
	var sharedList []*instance
	m.sharedMu.Lock()
	for _, s := range m.sharedPools {
		if inst := s.inst.Load(); inst != nil {
			sharedList = append(sharedList, inst)
		}
	}
	m.sharedMu.Unlock()
	var firstErr error
	for _, shared := range sharedList {
		err := queryContainerJSON(ctx, shared.controlClient, http.MethodPost, "/internal/v1/evict", map[string]any{
			"identity_hash": key,
			"uid":           uid,
			"force":         force,
		}, nil)
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// stopDedicated also covers explicit migration and isolation changes. A job
// may still be running after the request that started it has returned.
func (m *Manager) stopDedicated(ctx context.Context, key string, force bool) error {
	slot := lockSlot(&m.dedMu, m.dedicated, key, false)
	if slot == nil {
		return nil
	}
	inst := slot.inst.Load()
	if inst == nil {
		unlockSlot(&m.dedMu, m.dedicated, key, slot)
		return nil
	}
	if !force {
		last := inst.lastUsedNano.Load()
		slot.mu.Unlock()
		busy := sandbox.Conflict("busy", "cannot confirm dedicated workspace is idle")
		if inst.inFlight.Load() != 0 {
			return busy
		}
		state, err := instanceState(ctx, inst)
		if err != nil || state == nil || executorBusy(state) {
			return busy
		}
		slot.mu.Lock()
		if slot.inst.Load() != inst || inst.inFlight.Load() != 0 || inst.lastUsedNano.Load() != last {
			slot.mu.Unlock()
			return busy
		}
	}
	slot.inst.Store(nil)
	unlockSlot(&m.dedMu, m.dedicated, key, slot)
	m.destroyInstance(ctx, inst)
	return nil
}

// EvictIdentity stops any dedicated container for key and detaches helpers in
// shared containers prior to workspace deletion or live migration.
func (m *Manager) EvictIdentity(ctx context.Context, key string, uid int, force bool) error {
	if err := m.stopDedicated(ctx, key, force); err != nil {
		return err
	}
	return m.evictFromShared(ctx, key, uid, force)
}
