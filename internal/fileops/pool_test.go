package fileops

import (
	"context"
	"os"
	"runtime"
	"strings"
	"testing"
)

func testWorkspace(t *testing.T) owner {
	t.Helper()
	dir, err := os.MkdirTemp("", "runbox-pool-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	key := owner{dir: dir}
	if runtime.GOOS == "linux" && os.Geteuid() == 0 {
		key.uid = 23003
		if err = os.Chown(dir, key.uid, key.uid); err != nil {
			t.Fatal(err)
		}
	}
	return key
}

func TestPoolIsolationAndDrop(t *testing.T) {
	a, b := testWorkspace(t), testWorkspace(t)
	pool := NewPool()
	t.Cleanup(pool.Close)
	listDir := func(key owner) *process {
		t.Helper()
		h, err := pool.Start(t.Context(), key.dir, key.uid, Request{Op: List}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = h.Close(); err != nil {
			t.Fatal(err)
		}
		return h.process
	}
	one := listDir(a)
	if one != listDir(a) || one == listDir(b) {
		t.Fatal("reuse must match both directory and uid")
	}
	if _, err := pool.Do(t.Context(), a.dir, a.uid, Request{Op: Put, Path: "note", Limit: 1}, strings.NewReader("long")); err == nil {
		t.Fatal("expected upload failure")
	}
	if next := listDir(a); next == one {
		t.Fatal("reused an interrupted writer")
	}
	pool.Drop(a.dir)
	if pool.cached(a) != 0 || pool.cached(b) != 1 {
		t.Fatal("wrong idle processes after drop")
	}
	pool.Close()
	if len(pool.idle) > 0 {
		t.Fatal("close did not release idle processes")
	}
	if _, err := pool.Do(t.Context(), b.dir, b.uid, Request{Op: Initialize}, nil); err == nil {
		t.Fatal("accepted operation after close")
	}
}

func TestCanceledOperationAndRoot(t *testing.T) {
	a := testWorkspace(t)
	pool := NewPool()
	t.Cleanup(pool.Close)
	if a.uid != 0 {
		if _, err := pool.Do(t.Context(), a.dir, 0, Request{Op: Initialize}, nil); err == nil {
			t.Fatal("started file worker as root")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	h, err := pool.Start(ctx, a.dir, a.uid, Request{Op: Initialize}, nil)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	_ = h.Close()
	if pool.cached(a) != 0 {
		t.Fatal("canceled process returned to pool")
	}
}

func (p *Pool) cached(key owner) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for entry := range p.idle {
		if entry.proc.key == key {
			n++
		}
	}
	return n
}

func TestSameOwnerCanReuseMultipleHelpers(t *testing.T) {
	key := testWorkspace(t)
	pool := NewPool()
	t.Cleanup(pool.Close)
	for range 2 {
		var active []*Handle
		for range 3 {
			h, err := pool.Start(t.Context(), key.dir, key.uid, Request{Op: List}, nil)
			if err != nil {
				t.Fatal(err)
			}
			active = append(active, h)
		}
		if pool.cached(key) != 0 {
			t.Fatal("idle worker not reused")
		}
		for _, h := range active {
			if err := h.Close(); err != nil {
				t.Fatal(err)
			}
		}
		if pool.cached(key) != 3 {
			t.Fatal("parallel helpers unnecessarily discarded")
		}
	}
}
