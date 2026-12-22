package runner

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/executor"
	"github.com/xy200303/runbox/sdk/go"
)

func TestJobHistoryDoesNotThrottleOrWaitOnUnrelatedLogs(t *testing.T) {
	r := newTestRunner(t, nil)
	key := testKey(t, "busy")
	newJob := func(id string) *job {
		j := &job{state: sandbox.Job{ID: id, Status: "running"}, owner: key, done: make(chan struct{}), changed: make(chan struct{})}
		r.work.add(j)
		return j
	}
	busy := newJob("busy")
	newJob("target")
	busy.mu.Lock()
	defer busy.mu.Unlock()
	done := make(chan error, 1)
	go func() {
		for i := range jobHistory + 10 {
			j := newJob(fmt.Sprint(i))
			r.work.finish(j, &executor.Result{}, nil)
		}
		_, err := r.Job(context.Background(), testID("busy"), "target")
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("job lookup blocked on another job's log")
	}
	if len(r.work.jobs) != jobHistory+2 || r.work.jobs["busy"] != busy || r.work.jobs["0"] != nil {
		t.Fatal("history should evict only the oldest completed jobs")
	}
}
