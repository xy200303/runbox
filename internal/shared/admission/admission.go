// Package resource controls admission to the resource gateway for command and file operations.
package admission

import (
	"context"
	"slices"
	"sync"
	"time"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type Limits sandbox.AdmissionLimits

func (l Limits) Validate() error {
	for _, seconds := range []int{l.RetentionSeconds, l.SweepIntervalSeconds} {
		if seconds < 0 || int64(seconds) > 9223372036 {
			return sandbox.BadRequest("invalid cleanup duration")
		}
	}
	if l.MinFreeBytes < 0 || l.MinFreeInodes < 0 {
		return sandbox.BadRequest("volume thresholds must be nonnegative")
	}
	if !volumeSupported && (l.MinFreeBytes > 0 || l.MinFreeInodes > 0) {
		return sandbox.BadRequest("volume thresholds require Linux")
	}
	if l.MaxConcurrency < 0 || l.MaxConcurrency > 4096 {
		return sandbox.BadRequest("max_concurrency must be 0..4096")
	}
	if l.MaxIdentityConcurrency < 0 || l.MaxIdentityConcurrency > 4096 {
		return sandbox.BadRequest("max_identity_concurrency must be 0..4096")
	}
	if l.MaxQueue < 0 || l.MaxQueue > 4096 {
		return sandbox.BadRequest("max_queue must be 0..4096")
	}
	return nil
}

func (s Snapshot) Counters() sandbox.GatewayStats {
	return sandbox.GatewayStats{Admitted: s.Admitted, Rejected: s.Rejected, Waited: s.Waited, WaitUS: s.WaitUS}
}

type Snapshot struct {
	Admitted           uint64 `json:"admitted"`
	Waited             uint64 `json:"waited"`
	WaitUS             uint64 `json:"wait_us"`
	AllocationRejected uint64 `json:"allocation_rejected"`
	Limits
	Running  int    `json:"running"`
	Queued   int    `json:"queued"`
	Rejected uint64 `json:"rejected"`
	Canceled uint64 `json:"canceled"`
}

type waiter struct {
	budget   Budget
	ready    chan struct{}
	admitted bool
}

type account struct {
	kernel    KernelLimits
	namespace string
	running   int
	wait      []*waiter
}

type Admission struct {
	scheduleChanged chan struct{}
	rules           map[Scope]sandbox.PolicyValues
	mu              sync.Mutex
	state           Snapshot
	byKey           map[string]*account
	order           []string
	stopped         bool
}

func New(l Limits) *Admission {
	return &Admission{scheduleChanged: make(chan struct{}, 1), state: Snapshot{Limits: l}, byKey: map[string]*account{}}
}

func (a *Admission) Snapshot() Snapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state
}

// Configure affects future admissions only. Running work drains normally.
func (a *Admission) Configure(l Limits) error {
	if err := l.Validate(); err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	changed := a.state.SweepIntervalSeconds != l.SweepIntervalSeconds
	a.state.Limits = l
	if changed {
		select {
		case a.scheduleChanged <- struct{}{}:
		default:
		}
	}
	a.dispatch()
	return nil
}

func (a *Admission) ScheduleChanged() <-chan struct{} { return a.scheduleChanged }

func (a *Admission) hasRoom() bool {
	return a.state.MaxConcurrency == 0 || a.state.Running < a.state.MaxConcurrency
}

func (a *Admission) available(ac *account, b Budget) bool {
	return a.hasRoom() && (b.Concurrency == 0 || ac.running < b.Concurrency) && (ac.running == 0 || ac.kernel == b.Kernel)
}

func (a *Admission) grant(ac *account, b Budget) {
	ac.kernel = b.Kernel
	ac.running++
	a.state.Running++
	a.state.Admitted++
}

// Visit each waiting identity once per round. Never let a saturated identity
// keep a slot idle when another identity is eligible.
func (a *Admission) dispatch() {
	if a.stopped {
		return
	}
	for len(a.order) > 0 && a.hasRoom() {
		progress := false
		for n := len(a.order); n > 0 && a.hasRoom(); n-- {
			key := a.order[0]
			a.order = a.order[1:]
			ac := a.byKey[key]
			w := ac.wait[0]
			b := a.budget(key, ac.namespace)
			if a.available(ac, b) {
				w.budget = b
				ac.wait[0] = nil
				ac.wait = ac.wait[1:]
				a.state.Queued--
				a.grant(ac, b)
				w.admitted = true
				close(w.ready)
				progress = true
			}
			if len(ac.wait) > 0 {
				a.order = append(a.order, key)
			}
		}
		if !progress {
			return
		}
	}
}

func (a *Admission) release(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ac := a.byKey[key]
	ac.running--
	a.state.Running--
	if ac.running == 0 && len(ac.wait) == 0 {
		delete(a.byKey, key)
	}
	a.dispatch()
}

type Permit struct {
	Budget  Budget
	Wait    time.Duration
	Release func()
}

func canceled() error { return sandbox.NewError(408, "canceled", "request canceled while waiting") }

func (a *Admission) Acquire(ctx context.Context, key string) (Permit, error) {
	return a.AcquireFor(ctx, key, "")
}

func (a *Admission) AcquireFor(ctx context.Context, key, namespace string) (Permit, error) {
	a.mu.Lock()
	if ctx.Err() != nil || a.stopped {
		a.mu.Unlock()
		return Permit{}, canceled()
	}
	ac := a.byKey[key]
	if ac == nil {
		ac = &account{namespace: namespace}
	}
	b := a.budget(key, namespace)
	if len(ac.wait) == 0 && a.available(ac, b) {
		a.byKey[key] = ac
		a.grant(ac, b)
		a.mu.Unlock()
		return Permit{Budget: b, Release: sync.OnceFunc(func() { a.release(key) })}, nil
	}
	if a.state.Queued >= a.state.MaxQueue {
		a.state.Rejected++
		a.mu.Unlock()
		return Permit{}, sandbox.Conflict("busy", "resource gateway capacity reached")
	}
	start := time.Now()
	w := &waiter{ready: make(chan struct{})}
	if len(ac.wait) == 0 {
		a.order = append(a.order, key)
	}
	a.byKey[key] = ac
	ac.wait = append(ac.wait, w)
	a.state.Queued++
	a.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-w.ready:
	}
	a.mu.Lock()
	if w.admitted {
		wait := time.Since(start)
		a.state.Waited++
		a.state.WaitUS += uint64(wait.Microseconds())
		stopped := a.stopped || ctx.Err() != nil
		if stopped {
			a.state.Canceled++
		}
		a.mu.Unlock()
		if stopped {
			a.release(key)
			return Permit{}, canceled()
		}
		return Permit{Budget: w.budget, Wait: wait, Release: sync.OnceFunc(func() { a.release(key) })}, nil
	}
	idx := slices.Index(ac.wait, w)
	ac.wait = slices.Delete(ac.wait, idx, idx+1)
	if len(ac.wait) == 0 {
		i := slices.Index(a.order, key)
		a.order = slices.Delete(a.order, i, i+1)
		if ac.running == 0 {
			delete(a.byKey, key)
		}
	}
	a.state.Queued--
	a.state.Canceled++
	a.dispatch()
	a.mu.Unlock()
	return Permit{}, canceled()
}

func (a *Admission) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped {
		return
	}
	a.stopped = true
	for _, ac := range a.byKey {
		for _, w := range ac.wait {
			close(w.ready)
		}
	}
}

type Occupancy struct {
	sandbox.Workload
	Namespace string
}

// Occupancy copies only live counters. Filtering, formatting and database
// queries are deliberately outside the admission critical section.
func (a *Admission) Occupancy() (Snapshot, map[string]Occupancy) {
	a.mu.Lock()
	defer a.mu.Unlock()
	active := make(map[string]Occupancy, len(a.byKey))
	for key, ac := range a.byKey {
		active[key] = Occupancy{Workload: sandbox.Workload{Running: ac.running, Queued: len(ac.wait)}, Namespace: ac.namespace}
	}
	return a.state, active
}
