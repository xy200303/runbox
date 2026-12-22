package identity

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/xy200303/runbox/sdk/go"
)

func TestSlowUIDInsertDoesNotDelayExistingIdentities(t *testing.T) {
	r, err := Open(filepath.Join(t.TempDir(), "data.db"), 20000, 20002, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	first, _ := Resolve(sandbox.NewIdentity("existing"))
	next, _ := Resolve(sandbox.NewIdentity("new"))
	if _, err := r.Assign(first); err != nil {
		t.Fatal(err)
	}
	db, err := r.store.DB().DB()
	if err != nil {
		t.Fatal(err)
	}
	// Hold SQLite's only connection before the new identity attempts its insert.
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	before := db.Stats().WaitCount
	type result struct {
		uid int
		err error
	}
	results := make(chan result, 12)
	for range cap(results) {
		go func() { uid, err := r.Assign(next); results <- result{uid, err} }()
	}
	deadline := time.Now().Add(3 * time.Second)
	for db.Stats().WaitCount == before && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if db.Stats().WaitCount == before {
		t.Fatal("insert did not reach database")
	}
	touched := make(chan bool, 1)
	go func() {
		r.Touch(first.Key())
		_, ok := r.Lookup(first.Key())
		touched <- ok
	}()
	select {
	case ok := <-touched:
		if !ok {
			t.Fatal("existing identity disappeared")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("unrelated identity waited for database")
	}
	conn.Close()
	for range cap(results) {
		if got := <-results; got.err != nil || got.uid != 20001 {
			t.Fatalf("assignment = %+v", got)
		}
	}
}
