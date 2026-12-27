package service

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/shared/docker"
)

type stateTransport func(*http.Request) (*http.Response, error)

func (f stateTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReapRequiresConfirmedIdle(t *testing.T) {
	var removed atomic.Int32
	var exited atomic.Bool
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "DELETE" {
			removed.Add(1)
			w.WriteHeader(204)
			return
		}
		if exited.Load() {
			io.WriteString(w, `{"State":{"Status":"exited"}}`)
		} else {
			io.WriteString(w, `{"State":{"Status":"running"}}`)
		}
	}))
	defer daemon.Close()
	m := &Manager{ctx: t.Context(), docker: docker.NewDockerClient(daemon.URL), log: slog.New(slog.NewTextHandler(io.Discard, nil)), dedicated: make(map[string]*dedicatedSlot)}
	var probe func() string
	inst := &instance{dockerID: "fixture", transport: &http.Transport{}, idleTTL: time.Second, controlClient: &http.Client{Transport: stateTransport(func(*http.Request) (*http.Response, error) {
		s := probe()
		if s == "" {
			return nil, context.DeadlineExceeded
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(s))}, nil
	})}}
	set := func() {
		slot := lockSlot(&m.dedMu, m.dedicated, "test", true)
		slot.inst.Store(inst)
		unlockSlot(&m.dedMu, m.dedicated, "test", slot)
	}
	sweep := func(fn func() string, want int32) {
		t.Helper()
		probe = fn
		inst.lastUsedNano.Store(time.Now().Add(-time.Minute).UnixNano())
		m.reapIdleSlots(&m.dedMu, m.dedicated, time.Minute, "dedicated")
		if removed.Load() != want {
			t.Fatalf("unexpected deletes %d want %d", removed.Load(), want)
		}
	}
	set()
	for _, body := range []string{"", "", "", "null", `{"running_jobs":1}`, `{"active_ops":1}`, `{"active_sessions":1}`} {
		sweep(func() string { return body }, 0)
		if err := m.EvictIdentity(t.Context(), "test", 0, false); err == nil || removed.Load() != 0 {
			t.Fatal("explicit eviction discarded busy or unknown executor")
		}
	}
	sweep(func() string {
		if !m.dedicated["test"].mu.TryLock() {
			t.Fatal("probe held slot lock")
		}
		inst.touch()
		m.dedicated["test"].mu.Unlock()
		return "{}"
	}, 0)
	sweep(func() string { return "{}" }, 1)
	if len(m.dedicated) != 0 {
		t.Fatal("leaked idle slot")
	}
	set()
	exited.Store(true)
	for range 2 {
		sweep(func() string { return "" }, 1)
	}
	sweep(func() string { return "" }, 2)
}

func TestSlotChurn(t *testing.T) {
	var mu sync.Mutex
	table := map[string]*dedicatedSlot{}
	var wg sync.WaitGroup
	var active [100]atomic.Int32
	for range 32 {
		wg.Go(func() {
			for i := range 100 {
				key := fmt.Sprint(i)
				slot := lockSlot(&mu, table, key, true)
				if active[i].Add(1) != 1 {
					t.Error("unexpected duplicate")
				}
				mu.Lock()
				if table[key] != slot {
					t.Error("waiter acquired detached slot")
				}
				mu.Unlock()
				active[i].Add(-1)
				unlockSlot(&mu, table, key, slot)
			}
		})
	}
	wg.Wait()
	if len(table) != 0 {
		t.Fatal("leaked empty entries")
	}
}
