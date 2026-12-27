package service

import (
	"context"
	"net/http"
	"sync"
	"time"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func (m *Manager) reapLoop() {
	defer m.wg.Done()
	ticker := time.NewTicker(m.opts.ReapInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			m.reapIdleSlots(&m.dedMu, m.dedicated, m.opts.PoolConfig.IdleTTL, "dedicated")
			m.reapIdleSlots(&m.sharedMu, m.sharedPools, 0, "space")
		}
	}
}

func (m *Manager) reapIdleSlots(mu *sync.Mutex, table map[string]*dedicatedSlot, fallbackTTL time.Duration, label string) {
	mu.Lock()
	keys := make([]string, 0, len(table))
	slots := make([]*dedicatedSlot, 0, len(table))
	for k, s := range table {
		if label == "space" && (k == "" || k == "default") {
			continue
		}
		keys = append(keys, k)
		slots = append(slots, s)
	}
	mu.Unlock()

	for i, slot := range slots {
		if m.ctx.Err() != nil {
			return
		}
		inst := slot.inst.Load()
		if inst == nil {
			continue
		}
		ttl := inst.idleTTL
		if ttl <= 0 {
			ttl = fallbackTTL
		}
		last := inst.lastUsedNano.Load()
		if ttl <= 0 || inst.inFlight.Load() != 0 || time.Since(time.Unix(0, last)) < ttl {
			continue
		}
		// Probe outside the slot lock. An unknown state is never evidence of idleness.
		if !m.reapable(inst, ttl) {
			continue
		}
		slot.mu.Lock()
		if slot.inst.Load() != inst || inst.inFlight.Load() != 0 || inst.lastUsedNano.Load() != last || m.ctx.Err() != nil {
			slot.mu.Unlock()
			continue
		}
		slot.inst.Store(nil)
		unlockSlot(mu, table, keys[i], slot)
		m.log.Info("reaping idle container", "kind", label, "key", keys[i], "container_id", inst.id)
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		m.destroyInstance(cleanCtx, inst)
		cancel()
	}
}

func instanceState(parent context.Context, inst *instance) (*sandbox.ExecutorState, error) {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	var state *sandbox.ExecutorState
	err := queryContainerJSON(ctx, inst.controlClient, http.MethodGet, "/internal/v1/state", nil, &state)
	return state, err
}
func executorBusy(state *sandbox.ExecutorState) bool {
	return state.ActiveOps > 0 || state.RunningJobs > 0 || state.ActiveSessions > 0
}
func (m *Manager) reapable(inst *instance, ttl time.Duration) bool {
	state, err := instanceState(m.ctx, inst)
	if err != nil || state == nil {
		failures := inst.probeFailures.Add(1)
		if failures == 1 || failures%10 == 0 {
			m.log.Warn("cannot confirm container idle", "container_id", inst.id, "failures", failures, "error", err)
		}
		if failures < 3 {
			return false
		}
		inspectCtx, stop := context.WithTimeout(m.ctx, 3*time.Second)
		defer stop()
		return m.docker.ContainerExited(inspectCtx, inst.dockerID)
	}
	inst.probeFailures.Store(0)
	if executorBusy(state) || (state.LastActivityUnixMilli > 0 && time.Since(time.UnixMilli(state.LastActivityUnixMilli)) < ttl) {
		inst.touch()
		return false
	}
	return true
}
