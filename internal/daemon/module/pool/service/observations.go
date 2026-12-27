package service

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/monitor"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// Only sampling for this instance is serialized. No admission, dispatch
// or pool slot lock is held while an Admin client reads a sample.
type observation struct {
	mu           sync.Mutex
	ownerErrorAt time.Time
	cursor       uint64
	at           time.Time
	usage        *sandbox.ContainerUsage
	cores        *float64
	active       map[string]admission.Occupancy
	unavailable  bool
}

func (m *Manager) readInstance(ctx context.Context, in *instance, final bool) (sandbox.SandboxSample, map[string]admission.Occupancy) {
	o := &in.observation
	o.mu.Lock()
	defer o.mu.Unlock()
	if final || time.Since(o.at) >= time.Second {
		var next monitor.Sample
		err := queryContainerJSON(ctx, in.controlClient, http.MethodGet, "/internal/v1/measurements?after="+strconv.FormatUint(o.cursor, 10), nil, &next)
		now := time.Now()
		o.unavailable = err != nil
		o.cores = nil
		if err == nil {
			if o.usage != nil && next.Usage != nil && o.usage.CPUUsageUS != nil && next.Usage.CPUUsageUS != nil && *next.Usage.CPUUsageUS >= *o.usage.CPUUsageUS && now.After(o.at) {
				cores := float64(*next.Usage.CPUUsageUS-*o.usage.CPUUsageUS) / 1e6 / now.Sub(o.at).Seconds()
				o.cores = &cores
			}
			o.ownerErrorAt = next.OwnerErrorAt
			for _, e := range next.Events {
				e.Stateless = in.oneShot && in.subject == ""
				m.history.Record(e)
			}
			if !next.LostAt.IsZero() {
				m.missedAt.Store(next.LostAt.UnixMilli())
			}
			o.cursor, o.active, o.usage = next.Cursor, next.Active, next.Usage
		} else {
			o.active = nil
			o.usage = nil
			if final {
				m.missedAt.Store(now.UnixMilli())
			}
		}
		o.at = now
	}
	row := sandbox.SandboxSample{OwnerErrorAt: o.ownerErrorAt, ID: in.id, Image: in.image, Isolation: in.tier, Runtime: in.runtime, LastUsed: time.Unix(0, in.lastUsedNano.Load()).UTC(), Unavailable: o.unavailable, Usage: o.usage, CPUCoresUsed: o.cores}
	for _, v := range o.active {
		row.Running += v.Running
		row.Queued += v.Queued
	}
	return row, o.active
}

func (m *Manager) Observe(parent context.Context, history bool) monitor.PoolSample {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	out := monitor.PoolSample{}
	out.Active = map[string]admission.Occupancy{}
	m.warmMu.Lock()
	warm := map[string]bool{}
	for _, in := range m.warmList {
		warm[in.id] = true
	}
	m.warmMu.Unlock()
	var wg sync.WaitGroup
	var mu sync.Mutex
	slots := make(chan struct{}, 8)
	m.instances.Range(func(_, v any) bool {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			mu.Lock()
			out.Partial = true
			mu.Unlock()
			return false
		}
		wg.Add(1)
		go func(in *instance) {
			defer wg.Done()
			defer func() { <-slots }()
			row, active := m.readInstance(ctx, in, false)
			row.Standby = warm[in.id]
			mu.Lock()
			defer mu.Unlock()
			out.Partial = out.Partial || row.Unavailable
			out.Sandboxes = append(out.Sandboxes, row)
			monitor.AddActive(out.Active, active)
		}(v.(*instance))
		return true
	})
	wg.Wait()
	var load sandbox.Workload
	for _, v := range out.Active {
		load.Running += v.Running
		load.Queued += v.Queued
	}
	m.load.Store(&load)
	sort.Slice(out.Sandboxes, func(i, j int) bool { return out.Sandboxes[i].ID < out.Sandboxes[j].ID })
	if history {
		h := m.history.Since(0)
		out.Events, out.LostAt = h.Events, h.LostAt
		if t := time.UnixMilli(m.missedAt.Load()); t.After(out.LostAt) {
			out.LostAt = t
		}
	}
	return out
}

// Heartbeats read an immutable snapshot and never wait on a container.
func (m *Manager) Load() sandbox.Workload {
	if value := m.load.Load(); value != nil {
		return *value
	}
	return sandbox.Workload{}
}

func (m *Manager) observeLoop() {
	defer m.wg.Done()
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-tick.C:
			m.Observe(m.ctx, false)
		}
	}
}
