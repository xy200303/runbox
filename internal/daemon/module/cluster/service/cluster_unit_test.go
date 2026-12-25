package service

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/daemon/module/cluster/dto"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func TestChoose(t *testing.T) {
	node := func(id string) sandbox.NodeStatus {
		return sandbox.NodeStatus{
			ID:       id,
			Status:   "ready",
			Volume:   &sandbox.VolumeStatus{Available: true, BytesTotal: 1000, BytesFree: 800},
			Applied:  &sandbox.AdmissionLimits{},
			Features: map[string]bool{"python": true},
		}
	}
	full, limit := uint64(512), uint64(512)
	for name, change := range map[string]func(*sandbox.NodeStatus){
		"pending":          func(n *sandbox.NodeStatus) { n.Status = "pending" },
		"draining":         func(n *sandbox.NodeStatus) { n.Status = "draining" },
		"offline":          func(n *sandbox.NodeStatus) { n.Status = "offline" },
		"missing feature":  func(n *sandbox.NodeStatus) { delete(n.Features, "python") },
		"blocked":          func(n *sandbox.NodeStatus) { n.Volume.AllocationBlocked = true },
		"unhealthy volume": func(n *sandbox.NodeStatus) { n.Volume.Available = false },
		"no memory": func(n *sandbox.NodeStatus) {
			n.Container = &sandbox.ContainerUsage{MemoryBytes: &full, MemoryLimit: &limit}
		},
		"no budget": func(n *sandbox.NodeStatus) { n.Applied.MaxConcurrency = 1; n.Running = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			n := node("alpha")
			change(&n)
			if _, ok := Choose([]sandbox.NodeStatus{n}, []string{"python"}); ok {
				t.Fatal("ineligible worker selected")
			}
		})
	}
	a, b := node("alpha"), node("beta")
	a.Running = 500
	if _, ok := Choose([]sandbox.NodeStatus{a}, nil); !ok {
		t.Fatal("imposed a hidden concurrency limit")
	}
	if got, ok := Choose([]sandbox.NodeStatus{a, b}, nil); !ok || got.ID != "beta" {
		t.Fatal("should prefer idle worker")
	}
	a.Running = 0
	b.Assignments = 10
	if got, ok := Choose([]sandbox.NodeStatus{a, b}, nil); !ok || got.ID != "alpha" {
		t.Fatal("should prefer fewer assignments")
	}
}

func TestMonitorDeliveryBoundToAuthenticatedHeartbeat(t *testing.T) {
	c := &Controller{}
	n := NodeMeta{ID: "node_a", Epoch: "e1", Digest: digest("a")}
	p := &pendingProbe{
		probe:  dto.Probe{ID: "r1", Kind: "stop", Until: time.Now().Add(time.Minute)},
		node:   n.ID,
		boot:   "boot1",
		epoch:  n.Epoch,
		result: make(chan dto.Report, 1),
	}
	release := c.monitor.add(p)
	invalid := func(id, token string) {
		t.Helper()
		if err := c.ReceiveReport(id, p.probe.ID, token, func(*dto.Report) error { t.Fatal("decoded before authentication"); return nil }); err == nil {
			t.Fatal("unexpected reply accepted")
		}
	}
	invalid(n.ID, "a")
	old := n
	old.Epoch = "previous"
	if len(c.monitor.dispatch(n, "boot2")) != 0 || len(c.monitor.dispatch(old, "boot1")) != 0 {
		t.Fatal("work dispatched outside its generation")
	}
	var sends, decodes atomic.Int32
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() { sends.Add(int32(len(c.monitor.dispatch(n, "boot1")))) })
	}
	wg.Wait()
	if sends.Load() != 1 {
		t.Fatal("stop was not delivered exactly once")
	}
	invalid("node_b", "a")
	invalid(n.ID, "b")
	for range 32 {
		wg.Go(func() {
			_ = c.ReceiveReport(n.ID, p.probe.ID, "a", func(r *dto.Report) error { decodes.Add(1); r.Missing = true; return nil })
		})
	}
	wg.Wait()
	if decodes.Load() != 1 || len(p.result) != 1 || !(<-p.result).Missing {
		t.Fatal("expected a single response")
	}
	release()
	if len(c.monitor.byNode) != 0 {
		t.Fatal("request leaked")
	}
	invalid(n.ID, "a")
}

func TestExpiredOrAbandonedProbe(t *testing.T) {
	c := &Controller{}
	n := NodeMeta{ID: "node_1", Epoch: "epoch", Digest: digest("test")}
	for _, delta := range []time.Duration{-time.Minute, time.Minute} {
		p := &pendingProbe{probe: dto.Probe{ID: "r", Until: time.Now().Add(delta)}, node: n.ID, epoch: n.Epoch, boot: "boot"}
		release := c.monitor.add(p)
		if delta < 0 && len(c.monitor.dispatch(n, p.boot)) != 0 {
			t.Fatal("expired probe sent")
		}
		release()
		if len(c.monitor.dispatch(n, p.boot)) != 0 {
			t.Fatal("abandoned probe sent")
		}
	}
}

func TestTaskReferenceUsesAssignment(t *testing.T) {
	a := Assignment{NodeID: "node_one", Namespace: "acme", Subject: strings.Repeat("a", 64), Epoch: "e"}
	row := sandbox.TaskInfo{
		ID:           strings.Repeat("2", 32),
		NodeID:       "node_other",
		JobID:        "wrong",
		Namespace:    a.Namespace,
		IdentityHash: a.Subject,
		Status:       "running",
		StartedAt:    time.Now(),
	}
	result, ok := qualifyTask(row, a)
	if !ok || result.ID != "node_one."+a.Subject+"."+row.ID || result.NodeID != a.NodeID || result.JobID != row.ID {
		t.Fatal("untrusted task routing fields")
	}
	if (sample{NodeEpochTarget: NodeEpochTarget{NodeID: a.NodeID, Epoch: "stale"}}).owns(a) {
		t.Fatal("stale assignment accepted")
	}
	if (sample{NodeEpochTarget: NodeEpochTarget{NodeID: "node_other", Epoch: a.Epoch}}).owns(a) {
		t.Fatal("wrong worker accepted")
	}
	for _, field := range []string{"status", "id", "key", "namespace"} {
		altered := row
		switch field {
		case "status":
			altered.Status = "arbitrary"
		case "id":
			altered.ID = result.ID
		case "key":
			altered.IdentityHash = strings.Repeat("b", 64)
		case "namespace":
			altered.Namespace = "other"
		}
		if _, ok := qualifyTask(altered, a); ok {
			t.Fatalf("invalid %s accepted", field)
		}
	}
}
