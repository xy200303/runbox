package identity

import (
	"errors"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/xy200303/runbox/internal/store"
	"github.com/xy200303/runbox/sdk/go"
)

func TestUIDLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runbox.db")
	open := func() *Registry {
		reg, err := Open(path, 20000, 20001, slog.Default())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = reg.Close() })
		return reg
	}
	alice, err := Resolve(sandbox.ScopedIdentity("team", "alice"))
	if err != nil {
		t.Fatal(err)
	}
	bob, err := Resolve(sandbox.NewIdentity("bob"))
	if err != nil {
		t.Fatal(err)
	}
	r := open()
	uid, err := r.Assign(alice)
	if err != nil || uid != 20000 {
		t.Fatalf("first uid = %d, %v", uid, err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = open()
	if got, err := r.Assign(alice); err != nil || got != uid {
		t.Fatalf("after restart = %d, %v", got, err)
	}
	if err := r.Release(alice.Key(), func(int) error { return errors.New("still running") }); err == nil {
		t.Fatal("reap failure was not reported")
	}
	if _, err := r.Assign(bob); err == nil {
		t.Fatal("a UID with live processes was reused")
	}
	if err := r.Release(alice.Key(), func(got int) error {
		if got != uid {
			t.Fatalf("reaped uid %d, want %d", got, uid)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.store.Get(alice.Key()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("stale record: %v", err)
	}
	if got, err := r.Assign(bob); err != nil || got != uid {
		t.Fatalf("recycled uid = %d, %v", got, err)
	}
}
