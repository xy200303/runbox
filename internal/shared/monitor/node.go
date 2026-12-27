package monitor

import (
	"context"
	"github.com/xy200303/runbox/internal/shared/admission"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type PoolSample struct {
	Sample
	Partial   bool
	Sandboxes []sandbox.SandboxSample
}
type Pool interface {
	Observe(context.Context, bool) PoolSample
	Stats() sandbox.PoolStats
}

func AddActive(dst, src map[string]admission.Occupancy) {
	for k, v := range src {
		existing := dst[k]
		v.Running += existing.Running
		v.Queued += existing.Queued
		dst[k] = v
	}
}

func Live(ctx context.Context, a *admission.Admission, p Pool) (admission.Snapshot, map[string]admission.Occupancy, bool) {
	snapshot, active := a.Occupancy()
	if p == nil {
		return snapshot, active, false
	}
	sample := p.Observe(ctx, false)
	AddActive(active, sample.Active)
	return snapshot, active, sample.Partial
}

func (q Query) Collect(ctx context.Context, local Sample, p Pool, volume sandbox.VolumeStatus) sandbox.Insights {
	var pool PoolSample
	if p != nil {
		pool = p.Observe(ctx, true)
	}
	result := q.Summarize(local, pool.Sample)
	result.Partial = result.Partial || pool.Partial
	if q.Machines {
		m := Machine(volume)
		if p != nil {
			ps := p.Stats()
			m.Pool = &ps
			m.Sandboxes = pool.Sandboxes
		}
		result.Machines = []sandbox.Machine{m}
	}
	return result
}
