package service

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"sync"
	"time"

	"github.com/xy200303/runbox/internal/daemon/module/cluster/dto"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const (
	probeBatch         = 32
	observationTimeout = 6 * time.Second
)

type pendingProbe struct {
	fileBytes         int
	probe             dto.Probe
	node, epoch, boot string
	digest            string
	result            chan dto.Report
}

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

func (m *monitorRequests) dispatch(n NodeMeta, boot string) []dto.Probe {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []dto.Probe
	var payload int
	for _, p := range m.byNode[n.ID] {
		if p.digest != "" || p.epoch != n.Epoch || p.boot != boot || !time.Now().Before(p.probe.Until) {
			continue
		}
		// Leave room for base64 encoding and metadata in the heartbeat.
		if payload+p.fileBytes > 3<<20 {
			continue
		}
		payload += p.fileBytes
		p.digest = n.Digest
		out = append(out, p.probe)
		if len(out) >= probeBatch {
			break
		}
	}
	return out
}

func (c *Controller) ReceiveReport(nodeID, id, token string, decode func(*dto.Report) error) error {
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
	var report dto.Report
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

func (c *Controller) request(ctx context.Context, id, epoch string, probe dto.Probe) (dto.Report, error) {
	if c.localHandler != nil && id == c.localNodeID {
		return c.localHandler(ctx, epoch, probe)
	}
	live, err := c.live(ctx, id)
	if err != nil || live == nil || live.Epoch != epoch || !live.Healthy {
		return dto.Report{}, notReady()
	}
	probe.ID = rand.Text()
	probe.Until, _ = ctx.Deadline()
	p := &pendingProbe{probe: probe, node: id, epoch: epoch, boot: live.Boot, result: make(chan dto.Report, 1)}
	if probe.File != nil {
		data, err := json.Marshal(probe.File)
		if err != nil || len(data) > 3<<20 {
			return dto.Report{}, sandbox.TooLarge("file request too large")
		}
		p.fileBytes = len(data)
	}
	remove := c.monitor.add(p)
	defer remove()
	c.wake(id)
	select {
	case <-ctx.Done():
		return dto.Report{}, notReady()
	case r := <-p.result:
		if r.Failed {
			return r, notReady()
		}
		return r, nil
	}
}
