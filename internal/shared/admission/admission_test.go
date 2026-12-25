package admission

import (
	"context"
	"testing"
	"time"
)

func acquire(t *testing.T, a *Admission, key string) Permit {
	t.Helper()
	p, err := a.Acquire(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func waitFor(t *testing.T, a *Admission, n int) {
	t.Helper()
	deadline := time.Now().Add(time.Second * 3)
	for a.Snapshot().Queued != n {
		if time.Now().After(deadline) {
			t.Fatalf("waiting for %d queued: %+v", n, a.Snapshot())
		}
		time.Sleep(time.Millisecond)
	}
}

func TestRoundRobinCancellationAndBounds(t *testing.T) {
	a := New(Limits{MaxConcurrency: 1, MaxQueue: 4})
	defer a.Close()
	initial := acquire(t, a, "initial")
	type grant struct {
		key string
		p   Permit
		err error
	}
	done := make(chan grant, 4)
	canceled, cancel := context.WithCancel(t.Context())
	defer cancel()
	for i, key := range []string{"a", "a", "b", "c"} {
		ctx := t.Context()
		if key == "c" {
			ctx = canceled
		}
		go func() { p, err := a.Acquire(ctx, key); done <- grant{key, p, err} }()
		waitFor(t, a, i+1)
	}
	if _, err := a.Acquire(t.Context(), "overflow"); err == nil {
		t.Fatal("unbounded queue")
	}
	cancel()
	got := <-done
	if got.key != "c" || got.err == nil {
		t.Fatal("cancellation ignored")
	}
	initial.Release()
	for _, want := range []string{"a", "b", "a"} {
		select {
		case got := <-done:
			if got.err != nil || got.key != want || got.p.Wait <= 0 {
				t.Fatalf("expected %s, got %+v", want, got)
			}
			got.p.Release()
			got.p.Release()
		case <-time.After(3 * time.Second):
			t.Fatal("stalled queue")
		}
	}
	if s := a.Snapshot(); s.Running != 0 || s.Queued != 0 || s.Rejected != 1 || s.Canceled != 1 || len(a.byKey) != 0 {
		t.Fatalf("unexpected accounting: %+v", s)
	}
}

func TestLimitChangesDrainWithoutPreemption(t *testing.T) {
	a := New(Limits{MaxConcurrency: 3, MaxIdentityConcurrency: 1})
	defer a.Close()
	first := acquire(t, a, "a")
	if _, err := a.Acquire(t.Context(), "a"); err == nil {
		t.Fatal("per-identity budget ignored")
	}
	second := acquire(t, a, "b")
	if err := a.Configure(Limits{MaxConcurrency: 1, MaxQueue: 1}); err != nil {
		t.Fatal(err)
	}
	grant := make(chan Permit, 1)
	go func() { p, _ := a.Acquire(t.Context(), "c"); grant <- p }()
	waitFor(t, a, 1)
	if a.Snapshot().Running != 2 {
		t.Fatal("active grants were preempted")
	}
	first.Release()
	if s := a.Snapshot(); s.Queued != 1 || s.Running != 1 {
		t.Fatalf("early admission: %+v", s)
	}
	if err := a.Configure(Limits{MaxConcurrency: 2}); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-grant:
		p.Release()
	case <-time.After(time.Second * 3):
		t.Fatal("raising limits did not wake waiter")
	}
	second.Release()
}

func TestShutdownWakesAllWaiters(t *testing.T) {
	a := New(Limits{MaxConcurrency: 1, MaxQueue: 1})
	first := acquire(t, a, "a")
	done := make(chan error, 1)
	go func() { _, err := a.Acquire(t.Context(), "b"); done <- err }()
	waitFor(t, a, 1)
	a.Close()
	first.Release()
	if err := <-done; err == nil {
		t.Fatal("admitted after shutdown")
	}
	if s := a.Snapshot(); s.Queued != 0 || s.Running != 0 {
		t.Fatal("leaked permits")
	}
}

func TestDefaultParallelismHasNoCeiling(t *testing.T) {
	a := New(Limits{})
	defer a.Close()
	// Hold more than the largest configurable positive limit concurrently.
	permits := make([]Permit, 8192)
	for i := range permits {
		permits[i] = acquire(t, a, "one")
		if permits[i].Wait != 0 {
			t.Fatal("default admission queued a request")
		}
	}
	if got := a.Snapshot(); got.Running != len(permits) || got.Rejected != 0 || got.Queued != 0 {
		t.Fatal(got)
	}
	// A hot limit must count all previously admitted work and never stop it.
	if err := a.Configure(Limits{MaxIdentityConcurrency: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Acquire(t.Context(), "one"); err == nil {
		t.Fatal("expected explicit gateway limit")
	}
	acquire(t, a, "two").Release()
	if err := a.Configure(Limits{}); err != nil {
		t.Fatal(err)
	}
	acquire(t, a, "one").Release()
	for _, p := range permits {
		p.Release()
	}
	if got := a.Snapshot(); got.Running != 0 || got.Rejected != 1 || got.Queued != 0 {
		t.Fatal(got)
	}
}

func TestVolumeThresholds(t *testing.T) {
	v := Volume{Available: true, BytesFree: 90, BytesTotal: 100, InodesTotal: 25, InodesFree: 10}
	for _, tc := range []struct {
		limits Limits
		volume Volume
		reason string
	}{
		{Limits{}, Volume{}, ""},
		{Limits{MinFreeBytes: 90, MinFreeInodes: 10}, v, ""},
		{Limits{MinFreeBytes: 91}, v, "low_disk_space"},
		{Limits{MinFreeInodes: 11}, v, "low_inodes"},
		{Limits{MinFreeInodes: 1}, Volume{Available: true}, "inode_stats_unavailable"},
		{Limits{MinFreeBytes: 1}, Volume{}, "volume_unavailable"},
	} {
		got := tc.limits.checkVolume(tc.volume)
		if got.Reason != tc.reason || got.AllocationBlocked != (tc.reason != "") {
			t.Fatalf("%+v got %+v", tc, got)
		}
	}
}
