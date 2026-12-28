package service

import (
	"context"
	"os"
	"path/filepath"
	"time"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func (m *Manager) triggerReplenish() {
	select {
	case m.replenish <- struct{}{}:
	default:
	}
}

func (m *Manager) warmLoop() {
	for {
		m.fillWarmPool()
		select {
		case <-m.ctx.Done():
			return
		case <-m.replenish:
		case <-time.After(10 * time.Second):
		}
	}
}

func (m *Manager) fillWarmPool() {
	target := m.opts.PoolConfig.WarmPoolSize
	if target <= 0 {
		return
	}
	for m.ctx.Err() == nil {
		m.warmMu.Lock()
		cur := len(m.warmList)
		m.warmMu.Unlock()
		if cur >= target {
			return
		}
		inst, err := m.spawnEphemeral(m.ctx, "", "", true, m.selectRuntime(sandbox.IsolationEphemeral, ""), containerOverrides{})
		if err != nil {
			m.log.Warn("warm standby container spawn failed", "error", err)
			return
		}
		m.warmMu.Lock()
		if m.ctx.Err() != nil || len(m.warmList) >= target {
			m.warmMu.Unlock()
			m.destroyInstance(context.Background(), inst)
			return
		}
		m.warmList = append(m.warmList, inst)
		m.warmMu.Unlock()
	}
}

func (m *Manager) popWarm() *instance {
	m.warmMu.Lock()
	defer m.warmMu.Unlock()
	n := len(m.warmList)
	if n == 0 {
		return nil
	}
	inst := m.warmList[n-1]
	m.warmList[n-1] = nil
	m.warmList = m.warmList[:n-1]
	m.triggerReplenish()
	return inst
}

func (m *Manager) spawnEphemeral(ctx context.Context, subject, workspaceDir string, netNone bool, runtime string, ov containerOverrides) (*instance, error) {
	tempDir := ""
	if workspaceDir == "" {
		tempDir = filepath.Join(m.opts.EphemeralDir, newID("tmp_"))
		if err := os.MkdirAll(tempDir, 0700); err != nil {
			return nil, err
		}
		workspaceDir = tempDir
	}
	return m.spawnInstance(ctx, sandbox.IsolationEphemeral, "", "single", subject, workspaceDir, runtime, true, netNone, sandbox.GroupNetworkNone, tempDir, 0, ov)
}

func (m *Manager) acquireEphemeral(ctx context.Context, req DispatchRequest) (*instance, func(), error) {
	rt := m.selectRuntime(sandbox.IsolationEphemeral, req.Runtime)
	ov := m.overridesForSpace(req.Space)
	m.stateMu.RLock()
	defImage := m.opts.PoolConfig.Image
	m.stateMu.RUnlock()
	isDefaultSpec := (ov.image == "" || ov.image == defImage) && ov.cpus == 0 && ov.memoryMB == 0 && ov.pids == 0

	var inst *instance
	var err error
	if req.Stateless {
		if isDefaultSpec && !req.Space.HasMounts {
			inst = m.popWarm()
		}
		if inst == nil {
			inst, err = m.spawnEphemeral(ctx, "", "", true, rt, ov)
			if err != nil {
				return nil, nil, err
			}
		}
	} else {
		if err := m.evictFromShared(ctx, req.Key, req.UID, false); err != nil {
			return nil, nil, err
		}
		if err := m.stopDedicated(ctx, req.Key, false); err != nil {
			return nil, nil, err
		}
		inst, err = m.spawnEphemeral(ctx, req.Key, req.Workspace, true, rt, ov)
		if err != nil {
			return nil, nil, err
		}
	}
	m.ephemeralActive.Add(1)
	release := func() {
		m.ephemeralActive.Add(-1)
		cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		m.destroyInstance(cleanCtx, inst)
	}
	return inst, release, nil
}
