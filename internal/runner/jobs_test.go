package runner

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/executor"
	"github.com/xy200303/runbox/sdk/go"
)

func TestJobLogWrapAndExpiry(t *testing.T) {
	r := newTestRunner(t, nil)
	ctx := context.Background()
	id := testID("log")
	j := &job{state: sandbox.Job{ID: "log", Status: "running"}, owner: testKey(t, "log"), changed: make(chan struct{}), done: make(chan struct{}), log: make([]byte, 12)}
	r.work.add(j)
	j.Write([]byte("discarded:"))
	j.Write([]byte("hello世界!"))
	r.work.finish(j, &executor.Result{}, nil)
	var all strings.Builder
	var offset int64
	for {
		chunk, err := r.JobOutput(ctx, id, "log", offset, 4, 0)
		if err != nil {
			t.Fatal(err)
		}
		if offset == 0 && chunk.DroppedBytes != 10 {
			t.Fatalf("gap %+v", chunk)
		}
		if chunk.NextOffset <= offset {
			t.Fatal("no progress")
		}
		all.WriteString(chunk.Output)
		offset = chunk.NextOffset
		if chunk.Done {
			break
		}
	}
	if all.String() != "hello世界!" {
		t.Fatalf("log %q", all.String())
	}
	if _, err := r.JobOutput(ctx, id, "log", 100, 0, 0); err == nil {
		t.Fatal("future offset accepted")
	}
	r.work.expire(time.Now().Add(jobRetention + time.Minute))
	if _, err := r.Job(ctx, id, "log"); err == nil {
		t.Fatal("job did not expire")
	}
}

func TestJobOutputWaitsForCompleteUTF8(t *testing.T) {
	r := newTestRunner(t, nil)
	ctx := context.Background()
	id := testID("log")
	j := &job{state: sandbox.Job{ID: "log", Status: "running"}, owner: testKey(t, "log"), changed: make(chan struct{}), done: make(chan struct{}), log: make([]byte, 16)}
	r.work.add(j)
	data := []byte("汉")
	j.Write(data[:1])
	first, err := r.JobOutput(ctx, id, "log", 0, 0, 0)
	if err != nil || first.NextOffset != 0 || first.Output != "" {
		t.Fatalf("partial rune published: %+v %v", first, err)
	}
	go func() {
		j.Write(data[1:2])
		j.Write(data[2:])
	}()
	next, err := r.JobOutput(ctx, id, "log", 0, 0, 2000)
	if err != nil || next.NextOffset != 3 || next.Output != "汉" {
		t.Fatalf("complete rune missing: %+v %v", next, err)
	}
}

func TestActiveWorkspaceSurvivesSweep(t *testing.T) {
	r := newTestRunner(t, func(c *config.Runner) { c.Retention = time.Hour })
	ctx := context.Background()
	id := testID("active")
	if _, err := r.SaveFile(ctx, id, "test", strings.NewReader("abc"), 3); err != nil {
		t.Fatal(err)
	}
	key := testKey(t, "active")
	later := time.Now().Add(2 * time.Hour)
	if !r.work.pin(key) {
		t.Fatal("pin failed")
	}
	n, err := r.sweepAt(ctx, later)
	r.work.unpin(key)
	if err != nil || n != 0 {
		t.Fatalf("swept pinned workspace: %d %v", n, err)
	}
	if n, err = r.sweepAt(ctx, later); err != nil || n != 1 {
		t.Fatalf("cleanup: %d %v", n, err)
	}
}
