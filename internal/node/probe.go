package node

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"sync"
	"time"

	"github.com/xy200303/runbox/sdk/go"
)

// The controller never connects to an advertised address. The existing
// outbound heartbeat delivers one-shot queries to an authenticated Worker.
// Replies use a separate connection so a slow sample cannot delay lease renewal.
type Probe struct {
	RetentionSeconds int           `json:"retention_seconds,omitempty"`
	ID               string        `json:"id"`
	Until            time.Time     `json:"until"`
	Kind             string        `json:"kind"`
	Subjects         []string      `json:"subjects,omitempty"`
	Stop             *StopRequest  `json:"stop,omitempty"`
	Migrate          *MigrateOrder `json:"migrate,omitempty"`
}

type MigrateOrder struct {
	Subject        string `json:"subject"`
	Namespace      string `json:"namespace,omitempty"`
	TargetEndpoint string `json:"target_endpoint"`
	ImportToken    string `json:"import_token"`
}

type StopRequest struct {
	Subject   string `json:"subject"`
	Namespace string `json:"namespace"`
	ID        string `json:"id"`
	Actor     string `json:"actor"`
	Request   string `json:"request"`
}

type Usage struct {
	Consumption *sandbox.ContainerUsage `json:"consumption,omitempty"`
	sandbox.Workload
	Jobs int       `json:"jobs,omitempty"`
	Seen time.Time `json:"seen,omitzero"`
}

// Only identity hashes, counters, job status and timestamps cross the
// management channel. Neither command input nor output is a part of this type.
type Report struct {
	Preview       *sandbox.CleanupPreview `json:"preview,omitempty"`
	Usage         map[string]Usage        `json:"usage,omitempty"`
	Tasks         []sandbox.TaskInfo      `json:"tasks,omitempty"`
	MigratedBytes int64                   `json:"migrated_bytes,omitempty"`
	Error         string                  `json:"error,omitempty"`
	Failed        bool                    `json:"failed,omitempty"`
	Missing       bool                    `json:"missing,omitempty"`
}

type pendingProbe struct {
	probe             Probe
	node, epoch, boot string
	digest            string
	result            chan Report
}

const probeBatch = 32

type monitorRequests struct {
	mu     sync.Mutex
	byNode map[string]map[string]*pendingProbe
}

func (m *monitorRequests) add(p *pendingProbe) func() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byNode == nil {
		m.byNode = make(map[string]map[string]*pendingProbe)
	}
	if m.byNode[p.node] == nil {
		m.byNode[p.node] = make(map[string]*pendingProbe)
	}
	m.byNode[p.node][p.probe.ID] = p
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.byNode[p.node], p.probe.ID)
		if len(m.byNode[p.node]) == 0 {
			delete(m.byNode, p.node)
		}
	}
}

// Mark each probe as delivered at most once. A lost response to a stop
// operation means an unknown outcome, never an automatic replay.
func (m *monitorRequests) dispatch(n Node, boot string) []Probe {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Probe
	for _, p := range m.byNode[n.ID] {
		if p.digest != "" || p.epoch != n.Epoch || p.boot != boot || !time.Now().Before(p.probe.Until) {
			continue
		}
		p.digest = n.Digest
		out = append(out, p.probe)
		// Each query contains at most one 500-identity page. Bound the combined
		// response independently of the execution and transfer gateway.
		if len(out) >= probeBatch {
			break
		}
	}
	return out
}

// Authenticate before decoding the larger, variable-length statistics body.
func (c *Controller) ReceiveReport(nodeID, id, token string, decode func(*Report) error) error {
	m := &c.monitor
	d := digest(token)
	m.mu.Lock()
	p := m.byNode[nodeID][id]
	valid := p != nil && p.digest != "" && time.Now().Before(p.probe.Until) && subtle.ConstantTimeCompare([]byte(p.digest), []byte(d)) == 1
	if valid {
		delete(m.byNode[nodeID], id)
	}
	m.mu.Unlock()
	if !valid {
		return sandbox.Unauthorized("invalid or expired observation")
	}
	var report Report
	if err := decode(&report); err != nil {
		return err
	}
	select {
	case p.result <- report:
		return nil
	default:
		return sandbox.Conflict("duplicate_reply", "observation already delivered")
	}
}

func (c *Controller) request(ctx context.Context, id, epoch string, probe Probe) (Report, error) {
	if c.localHandler != nil && id == c.localNodeID {
		return c.localHandler(ctx, epoch, probe)
	}
	live, err := c.live(ctx, id)
	if err != nil || live == nil || live.Epoch != epoch || !live.Healthy {
		return Report{}, notReady()
	}
	probe.ID = rand.Text()
	probe.Until, _ = ctx.Deadline()
	p := &pendingProbe{probe: probe, node: id, epoch: epoch, boot: live.Boot, result: make(chan Report, 1)}
	remove := c.monitor.add(p)
	defer remove()
	c.wake(id)
	select {
	case <-ctx.Done():
		return Report{}, notReady()
	case r := <-p.result:
		if r.Failed {
			return Report{}, notReady()
		}
		return r, nil
	}
}

func (w *Worker) report(parent context.Context, p Probe) {
	state := w.current.Load()
	if state == nil || !state.ready || !sandbox.ValidNamespace(p.ID) || !time.Now().Before(p.Until) {
		return
	}
	deadline := p.Until
	if state.until.Before(deadline) {
		deadline = state.until
	}
	ctx, cancel := context.WithDeadline(parent, deadline)
	defer cancel()
	r := w.collect(ctx, p)
	var ack struct{}
	// Never replay a management operation after an ambiguous response.
	_ = w.post(ctx, "/cluster/v1/nodes/"+w.local.NodeID+"/observations/"+p.ID, w.local.NodeToken, r, &ack)
}

func (w *Worker) collect(ctx context.Context, p Probe) Report {
	switch p.Kind {
	case "cleanup":
		if p.RetentionSeconds <= 0 || int64(p.RetentionSeconds) > 9223372036 {
			return Report{Failed: true}
		}
		preview := w.runner.PreviewCleanup(p.RetentionSeconds)
		return Report{Preview: &preview}
	case "stop":
		q := p.Stop
		if q == nil {
			return Report{Failed: true}
		}
		ns, ok := w.leases.Load(q.Subject)
		if !ok || ns != q.Namespace {
			return Report{Missing: true}
		}
		row, err := w.runner.StopTask(ctx, q.ID, q.Actor, q.Request, func(ns, key string) bool { return key == q.Subject && ns == q.Namespace })
		if err != nil && w.pool != nil {
			row, err = w.pool.StopTask(ctx, q.ID, func(ns, key string) bool { return key == q.Subject && ns == q.Namespace })
		}
		if err != nil {
			if e, ok := err.(*sandbox.Error); ok && e.Status == 404 {
				return Report{Missing: true}
			}
			return Report{Failed: true}
		}
		return Report{Tasks: []sandbox.TaskInfo{row}}
	case "migrate":
		if p.Migrate == nil {
			return Report{Failed: true}
		}
		n, err := streamWorkspaceOut(ctx, w.client, w.runner, w.pool, *p.Migrate)
		if err != nil {
			if e, ok := err.(*sandbox.Error); ok && e.Status == 404 {
				return Report{Missing: true}
			}
			return Report{Failed: true, Error: err.Error()}
		}
		return Report{MigratedBytes: n}
	case "usage":
		if len(p.Subjects) != 1 {
			return Report{Failed: true}
		}
		key := p.Subjects[0]
		if _, ok := w.leases.Load(key); !ok {
			return Report{Missing: true}
		}
		return Report{Usage: map[string]Usage{key: {Consumption: w.runner.GroupUsage(key)}}}
	case "tasks":
		tasks := w.runner.Tasks(func(string) bool { return true })
		if w.pool != nil {
			tasks = append(tasks, w.pool.Tasks(ctx, func(string) bool { return true })...)
		}
		return Report{Tasks: tasks}
	case "identities", "overview", "namespaces":
		_, active := w.runner.Settings().Admission().Occupancy()
		out := map[string]Usage{}
		if p.Kind == "identities" {
			for _, key := range p.Subjects {
				if _, ok := w.leases.Load(key); ok {
					out[key] = Usage{Workload: active[key].Workload, Seen: w.runner.LastSeen(key)}
				}
			}
		} else {
			for key, a := range active {
				u := Usage{Workload: a.Workload}
				if p.Kind == "namespaces" && a.Running > 0 {
					if ctx.Err() != nil {
						return Report{Failed: true}
					}
					u.Consumption = w.runner.GroupUsage(key)
				}
				out[key] = u
			}
			if p.Kind == "overview" {
				tasks := w.runner.Tasks(func(string) bool { return true })
				if w.pool != nil {
					tasks = append(tasks, w.pool.Tasks(ctx, func(string) bool { return true })...)
				}
				for _, task := range tasks {
					if task.Status == "running" {
						u := out[task.IdentityHash]
						u.Jobs++
						out[task.IdentityHash] = u
					}
				}
			}
		}
		return Report{Usage: out}
	}
	return Report{Failed: true}
}
