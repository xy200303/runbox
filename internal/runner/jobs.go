package runner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/xy200303/runbox/internal/audit"
	"github.com/xy200303/runbox/internal/executor"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/sdk/go"
)

const (
	jobRetention = 30 * time.Minute
	jobHistory   = 64
	maxJobLog    = 1 << 20
)

type activities struct {
	mu        sync.Mutex
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	active    map[string]int
	jobsMu    sync.Mutex
	jobs      map[string]*job
	completed []finishedJob
}

func newActivities() *activities {
	ctx, cancel := context.WithCancel(context.Background())
	return &activities{ctx: ctx, cancel: cancel, active: make(map[string]int), jobs: make(map[string]*job)}
}

func (a *activities) pin(key string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx.Err() != nil || a.active[key] < 0 {
		return false
	}
	a.active[key]++
	a.wg.Add(1)
	return true
}
func (a *activities) unpin(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active[key]--; a.active[key] == 0 {
		delete(a.active, key)
	}
	a.wg.Done()
}

func (a *activities) close() {
	a.mu.Lock()
	a.cancel()
	a.mu.Unlock()
	a.wg.Wait()
}

// A negative count reserves the UID for deletion without blocking any caller.
func (a *activities) beginRemoval(key string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx.Err() != nil || a.active[key] != 0 {
		return false
	}
	a.active[key] = -1
	a.wg.Add(1)
	return true
}

func (a *activities) endRemoval(key string, removed bool) {
	if removed {
		a.jobsMu.Lock()
		for id, j := range a.jobs {
			if j.owner == key {
				delete(a.jobs, id)
			}
		}
		a.completed = slices.DeleteFunc(a.completed, func(f finishedJob) bool { return a.jobs[f.id] == nil })
		a.jobsMu.Unlock()
	}
	a.mu.Lock()
	delete(a.active, key)
	a.wg.Done()
	a.mu.Unlock()
}

type finishedJob struct {
	id string
	at time.Time
}

// Only completed jobs count against retention. No job or log lock is taken
// while looking up another job or admitting a command or transfer.
func (a *activities) trimLocked(now time.Time) {
	for len(a.completed) > 0 && (len(a.completed) > jobHistory || now.Sub(a.completed[0].at) >= jobRetention) {
		delete(a.jobs, a.completed[0].id)
		a.completed[0] = finishedJob{}
		a.completed = a.completed[1:]
	}
}

func (a *activities) expire(now time.Time) {
	a.jobsMu.Lock()
	defer a.jobsMu.Unlock()
	a.trimLocked(now)
}

func (a *activities) add(j *job) {
	a.jobsMu.Lock()
	defer a.jobsMu.Unlock()
	a.jobs[j.state.ID] = j
}

func (a *activities) finish(j *job, res *executor.Result, err error) {
	j.finish(res, err)
	a.jobsMu.Lock()
	defer a.jobsMu.Unlock()
	if a.jobs[j.state.ID] == j {
		now := time.Now()
		a.completed = append(a.completed, finishedJob{id: j.state.ID, at: now})
		a.trimLocked(now)
	}
}

type job struct {
	budget    resource.Budget
	namespace string
	owner     string
	cancel    context.CancelFunc
	done      chan struct{}
	mu        sync.Mutex
	state     sandbox.Job
	log       []byte
	changed   chan struct{}
}

func (j *job) snapshot() sandbox.Job {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.state
}

// Write retains a bounded byte ring. Cursors count all bytes, including
// evicted ones, so slow readers can detect a gap without retrying forever.
func (j *job) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	n := len(p)
	j.state.OutputBytes += int64(n)
	if len(p) > len(j.log) {
		p = p[len(p)-len(j.log):]
	}
	start := int((j.state.OutputBytes - int64(len(p))) % int64(len(j.log)))
	written := copy(j.log[start:], p)
	copy(j.log, p[written:])
	close(j.changed)
	j.changed = make(chan struct{})
	return n, nil
}

func (j *job) finish(res *executor.Result, err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now().UTC()
	j.state.FinishedAt = &now
	switch {
	case errors.Is(err, executor.ErrTimeout):
		j.state.Status = "timed_out"
	case errors.Is(err, executor.ErrCanceled):
		j.state.Status = "canceled"
	case err != nil:
		j.state.Status = "failed"
	default:
		j.state.ExitCode = &res.ExitCode
		if res.ExitCode == 0 {
			j.state.Status = "succeeded"
		} else {
			j.state.Status = "failed"
		}
	}
	if err != nil {
		j.state.Error = err.Error()
	}
	close(j.changed)
	close(j.done)
}

func (r *Runner) StartJob(ctx context.Context, id sandbox.Identity, req sandbox.Command) (sandbox.Job, error) {
	timeout, err := commandTimeout(req.TimeoutSeconds)
	if err != nil {
		return sandbox.Job{}, err
	}
	run, err := r.reserve(ctx, id, req.Command, timeout)
	if err != nil {
		return sandbox.Job{}, err
	}
	jobCtx, cancel := context.WithCancel(r.work.ctx)
	var nonce [16]byte
	rand.Read(nonce[:])
	state := sandbox.Job{ID: hex.EncodeToString(nonce[:]), Status: "running", StartedAt: time.Now().UTC()}
	j := &job{budget: run.budget, state: state, owner: run.key, namespace: id.Namespace, log: make([]byte, min(maxJobLog, run.spec.MaxStdout)), cancel: cancel, done: make(chan struct{}), changed: make(chan struct{})}
	r.work.add(j)
	run.spec.Stdout, run.spec.Stderr = j, j
	go func() {
		defer cancel()
		res, err := executor.Run(jobCtx, run.spec)
		// Publish completion only after releasing the execution slot.
		run.release()
		r.work.finish(j, res, err)
	}()
	return state, nil
}

func (r *Runner) Jobs(ctx context.Context, id sandbox.Identity) ([]sandbox.Job, error) {
	caller, err := resolve(ctx, id)
	if err != nil {
		return nil, err
	}
	r.work.jobsMu.Lock()
	r.work.trimLocked(time.Now())
	var owned []*job
	for _, j := range r.work.jobs {
		if j.owner == caller.Key() {
			owned = append(owned, j)
		}
	}
	r.work.jobsMu.Unlock()
	jobs := make([]sandbox.Job, 0, len(owned))
	for _, j := range owned {
		jobs = append(jobs, j.snapshot())
	}
	sort.Slice(jobs, func(i, k int) bool { return jobs[i].StartedAt.After(jobs[k].StartedAt) })
	return jobs, nil
}

func (r *Runner) findJob(ctx context.Context, id sandbox.Identity, jobID string) (*job, error) {
	caller, err := resolve(ctx, id)
	if err != nil {
		return nil, err
	}
	r.work.jobsMu.Lock()
	defer r.work.jobsMu.Unlock()
	r.work.trimLocked(time.Now())
	j := r.work.jobs[jobID]
	if j == nil || j.owner != caller.Key() {
		return nil, sandbox.NotFound("job not found")
	}
	return j, nil
}

func (r *Runner) Job(ctx context.Context, id sandbox.Identity, jobID string) (sandbox.Job, error) {
	j, err := r.findJob(ctx, id, jobID)
	if err != nil {
		return sandbox.Job{}, err
	}
	return j.snapshot(), nil
}

func (r *Runner) StopJob(ctx context.Context, id sandbox.Identity, jobID string) (sandbox.Job, error) {
	j, err := r.findJob(ctx, id, jobID)
	if err != nil {
		return sandbox.Job{}, err
	}
	return stopJob(ctx, j)
}

func stopJob(ctx context.Context, j *job) (sandbox.Job, error) {
	j.cancel()
	select {
	case <-j.done:
		return j.snapshot(), nil
	case <-ctx.Done():
		return sandbox.Job{}, sandbox.NewError(408, "canceled", "request canceled")
	}
}

func (r *Runner) JobOutput(ctx context.Context, id sandbox.Identity, jobID string, offset int64, limit, waitMS int) (sandbox.JobOutput, error) {
	var out sandbox.JobOutput
	if offset < 0 || limit < 0 || limit > 65536 || (limit > 0 && limit < 4) || waitMS < 0 || waitMS > 30000 {
		return out, sandbox.BadRequest("invalid offset, limit (4..65536), or wait_ms (0..30000)")
	}
	if limit == 0 {
		limit = 65536
	}
	j, err := r.findJob(ctx, id, jobID)
	if err != nil {
		return out, err
	}
	j.mu.Lock()
	if offset > j.state.OutputBytes {
		j.mu.Unlock()
		return out, sandbox.BadRequest("offset exceeds current output")
	}
	out = j.outputLocked(offset, limit)
	if waitMS == 0 || out.Done || out.NextOffset != offset {
		j.mu.Unlock()
		return out, nil
	}
	// A write may contain just the first byte of a multi-byte character.
	// Keep the same long-poll deadline until a complete character arrives.
	timer := time.NewTimer(time.Duration(waitMS) * time.Millisecond)
	defer timer.Stop()
	for {
		changed := j.changed
		j.mu.Unlock()
		select {
		case <-ctx.Done():
			return out, sandbox.NewError(408, "canceled", "request canceled")
		case <-timer.C:
			return out, nil
		case <-changed:
		}
		j.mu.Lock()
		out = j.outputLocked(offset, limit)
		if out.Done || out.NextOffset != offset {
			j.mu.Unlock()
			return out, nil
		}
	}
}

func (j *job) outputLocked(offset int64, limit int) sandbox.JobOutput {
	var out sandbox.JobOutput
	total := j.state.OutputBytes
	out.Status = j.state.Status
	out.Offset = max(offset, total-int64(len(j.log)))
	out.DroppedBytes = out.Offset - offset
	data := make([]byte, min(int64(limit), total-out.Offset))
	n := copy(data, j.log[out.Offset%int64(len(j.log)):])
	copy(data[n:], j.log)
	if j.state.FinishedAt == nil || out.Offset+int64(len(data)) < total {
		for i := max(0, len(data)-3); i < len(data); i++ {
			if utf8.RuneStart(data[i]) && !utf8.FullRune(data[i:]) {
				data = data[:i]
				break
			}
		}
	}
	out.NextOffset = out.Offset + int64(len(data))
	out.Output = string(data)
	out.Done = j.state.FinishedAt != nil && out.NextOffset == total
	return out
}

func taskInfo(j *job, state sandbox.Job) sandbox.TaskInfo {
	return sandbox.TaskInfo{ID: state.ID, IdentityHash: j.owner, Namespace: j.namespace, Status: state.Status, StartedAt: state.StartedAt, FinishedAt: state.FinishedAt}
}

func (r *Runner) Tasks(allows func(string) bool) []sandbox.TaskInfo {
	r.work.jobsMu.Lock()
	r.work.trimLocked(time.Now())
	list := make([]*job, 0, len(r.work.jobs))
	for _, j := range r.work.jobs {
		list = append(list, j)
	}
	r.work.jobsMu.Unlock()
	out := make([]sandbox.TaskInfo, 0)
	for _, j := range list {
		if allows(j.namespace) {
			task := taskInfo(j, j.snapshot())
			if task.Status == "running" && r.admission != nil {
				task.PolicyChanged = r.admission.JobPolicyChanged(j.owner, j.namespace, j.budget)
			}
			out = append(out, task)
		}
	}
	sort.Slice(out, func(i, k int) bool { return out[i].StartedAt.After(out[k].StartedAt) })
	return out
}

func (r *Runner) StopTask(ctx context.Context, id, actor, requestID string, allows func(namespace, key string) bool) (sandbox.TaskInfo, error) {
	r.work.jobsMu.Lock()
	r.work.trimLocked(time.Now())
	j := r.work.jobs[id]
	r.work.jobsMu.Unlock()
	if j == nil || !allows(j.namespace, j.owner) {
		return sandbox.TaskInfo{}, sandbox.NotFound("task not found")
	}
	if r.state != nil {
		event := audit.Event{Actor: actor, RequestID: requestID, Action: "task.stop.request", Target: id}
		if j.namespace != "" {
			event.Namespaces = []string{j.namespace}
		}
		if err := audit.Record(r.state.DB().WithContext(ctx), event); err != nil {
			return sandbox.TaskInfo{}, err
		}
	}
	state, err := stopJob(ctx, j)
	if err != nil {
		return sandbox.TaskInfo{}, err
	}
	return taskInfo(j, state), nil
}
