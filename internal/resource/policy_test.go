package resource

import (
	"maps"
	"testing"
	"time"

	"github.com/xy200303/runbox/sdk/go"
)

func TestPolicyLayersAndExplicitZero(t *testing.T) {
	a := New(Limits{MaxIdentityConcurrency: 2})
	defer a.Close()
	ns := Scope{Namespace: "acme"}
	user := Scope{Namespace: "acme", Key: "u"}
	original := sandbox.PolicyValues{"max_upload_bytes": 100, "max_timeout_seconds": 60}
	a.Publish(Scope{}, original)
	original["max_upload_bytes"] = 1
	a.Publish(ns, sandbox.PolicyValues{"max_upload_bytes": 50, "max_identity_concurrency": 1})
	a.Publish(user, sandbox.PolicyValues{"max_upload_bytes": 0})
	view := a.Policy(user)
	if view.Sources["max_upload_bytes"] != "identity" || view.Sources["max_identity_concurrency"] != "namespace" || view.Sources["max_timeout_seconds"] != "default" {
		t.Fatalf("unexpected sources %v", view.Sources)
	}
	view.Overrides["max_upload_bytes"] = 1
	view.Effective["max_upload_bytes"] = 1
	for _, tc := range []struct {
		key, ns     string
		limit       int64
		concurrency int
	}{
		{"u", "acme", 150, 1}, {"v", "acme", 50, 1}, {"x", "", 100, 2}, {"y", "other", 100, 2},
	} {
		p, err := a.AcquireFor(t.Context(), tc.key, tc.ns)
		if err != nil {
			t.Fatal(err)
		}
		if p.Budget.Upload(150) != tc.limit || p.Budget.Concurrency != tc.concurrency || p.Budget.TimeoutSeconds != 60 || p.Budget.Upload(30) != 30 {
			t.Fatalf("scope %v got %+v", tc, p.Budget)
		}
		p.Release()
	}
	a.Publish(user, nil)
	if got := a.Policy(user); got.Effective["max_upload_bytes"] != 50 || len(got.Overrides) != 0 {
		t.Fatalf("reset: %+v", got)
	}
	if _, ok := a.Overrides(Scope{})["max_identity_concurrency"]; ok {
		t.Fatal("gateway default should not mask live updates on the worker")
	}
}

func TestQueuedPermitUsesCurrentPolicy(t *testing.T) {
	a := New(Limits{MaxIdentityConcurrency: 1, MaxQueue: 1})
	defer a.Close()
	initial := acquire(t, a, "u")
	defer initial.Release()
	result := make(chan Permit, 1)
	go func() { p, _ := a.Acquire(t.Context(), "u"); result <- p }()
	waitFor(t, a, 1)
	a.Publish(Scope{Key: "u"}, sandbox.PolicyValues{"max_identity_concurrency": 0, "max_stdout_bytes": 1024})
	select {
	case p := <-result:
		if p.Release == nil {
			t.Fatal("missing permit")
		}
		defer p.Release()
		if p.Budget.Stdout(4096) != 1024 || initial.Budget.Stdout(4096) != 4096 {
			t.Fatal("wrong permit snapshot")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("queue stalled on policy change")
	}
}

func TestKernelChangeDrainsOnlyAffectedIdentity(t *testing.T) {
	a := New(Limits{})
	defer a.Close()
	first := acquire(t, a, "u")
	second := acquire(t, a, "u")
	a.Publish(Scope{Key: "u"}, sandbox.PolicyValues{"memory_swap_max_bytes": 0})
	if _, err := a.Acquire(t.Context(), "u"); err == nil {
		t.Fatal("changed shared limits while running")
	}
	other := acquire(t, a, "v")
	defer other.Release()
	first.Release()
	if _, err := a.Acquire(t.Context(), "u"); err == nil {
		t.Fatal("did not wait for all prior permits")
	}
	second.Release()
	for range 4 {
		p := acquire(t, a, "u")
		defer p.Release()
		if !p.Budget.Kernel.SwapLimited || p.Budget.Kernel.SwapMax != 0 {
			t.Fatal("lost explicit swap prohibition")
		}
	}
}

func TestKernelControlsAndCapability(t *testing.T) {
	k := KernelLimits{MemoryHigh: 8192, MemoryMax: 16384, SwapLimited: true, CPUMillis: 500, PIDs: 12}
	want := map[string]string{"memory.high": "8192", "memory.max": "16384", "memory.swap.max": "0", "cpu.max": "50000 100000", "cpu.weight": "100", "pids.max": "12"}
	if got := controlValues(k); !maps.Equal(got, want) {
		t.Fatal(got)
	}
	if got := controlValues(KernelLimits{}); got["memory.swap.max"] != "max" || got["cpu.max"] != "max 100000" {
		t.Fatal(got)
	}
	if _, err := OpenGroups(t.TempDir()); err == nil {
		t.Fatal("accepted non-cgroup root")
	}
	g, err := OpenGroups("")
	if err != nil || g.Enabled() {
		t.Fatal("unexpected delegation")
	}
	if _, err = g.Prepare("key", k); err == nil {
		t.Fatal("kernel requirements not enforced")
	}
	for name, n := range map[string]int64{"memory_high_bytes": 1, "memory_max_bytes": 4095, "max_identity_concurrency": 4097, "cpu_weight": 10001, "cpu_millis": 9, "max_timeout_seconds": 9223372037, "max_stdout_bytes": 1023, "pids_max": -1, "max_upload_bytes": 1 << 53, "unknown": 0} {
		if ValidateField(name, n) == nil {
			t.Fatalf("invalid %s=%d accepted", name, n)
		}
	}
}
