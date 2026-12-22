package scheduler

import (
	"testing"

	"github.com/xy200303/runbox/sdk/go"
)

func TestChoose(t *testing.T) {
	node := func(id string) sandbox.NodeStatus {
		return sandbox.NodeStatus{ID: id, Status: "ready", Volume: &sandbox.VolumeStatus{Available: true, BytesTotal: 1000, BytesFree: 800}, Applied: &sandbox.AdmissionLimits{}, Features: map[string]bool{"python": true}}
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
