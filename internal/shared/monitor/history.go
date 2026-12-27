// Package monitor keeps bounded, process-local execution metadata. It does
// not sample commands, outputs, file contents or environment variables.
package monitor

import (
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/xy200303/runbox/internal/shared/admission"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

var startedAt = time.Now().UTC()

// A sequence cursor lets the pool import completed executions once, even
// when several Admin sessions refresh the same container.
type Journal struct {
	mu     sync.Mutex
	rows   []sandbox.Execution
	seq    uint64
	lostAt time.Time
}

type Sample struct {
	OwnerErrorAt time.Time
	Cursor       uint64
	LostAt       time.Time
	Events       []sandbox.Execution
	Active       map[string]admission.Occupancy
	Usage        *sandbox.ContainerUsage
}

const Capacity = 8192

func (j *Journal) Record(e sandbox.Execution) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.rows) < Capacity {
		j.rows = append(j.rows, e)
	} else {
		index := j.seq % Capacity
		if t := j.rows[index].FinishedAt; t.After(j.lostAt) {
			j.lostAt = t
		}
		j.rows[index] = e
	}
	j.seq++
}
func (j *Journal) Since(cursor uint64) Sample {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := Sample{Cursor: j.seq}
	first := j.seq - uint64(len(j.rows))
	if cursor < first || cursor > j.seq {
		cursor = first
		out.LostAt = j.lostAt
	}
	out.Events = make([]sandbox.Execution, 0, j.seq-cursor)
	for i := cursor; i < j.seq; i++ {
		out.Events = append(out.Events, j.rows[i%Capacity])
	}
	return out
}

type Query struct {
	Start, End         time.Time
	Step               time.Duration
	Groups, Namespaces []string
	Machines           bool
}

func (q Query) Allows(e sandbox.Execution) bool {
	return (q.Groups == nil || slices.Contains(q.Groups, e.Group)) && (q.Namespaces == nil || slices.Contains(q.Namespaces, e.Namespace))
}

func (q Query) Empty() sandbox.Insights {
	result := sandbox.Insights{StartedAt: startedAt, ObservedAt: q.End, CoverageStart: startedAt, Recent: []sandbox.Execution{}, Failures: []sandbox.Execution{}}
	for t := q.Start; t.Before(q.End) && len(result.Intervals) < 48; t = t.Add(q.Step) {
		result.Intervals = append(result.Intervals, sandbox.Interval{Start: t})
	}
	return result
}

func (q Query) Summarize(samples ...Sample) sandbox.Insights {
	out := q.Empty()
	keys := map[string]bool{}
	for _, s := range samples {
		if s.LostAt.After(q.Start) {
			out.Partial = true
			if s.LostAt.After(out.CoverageStart) {
				out.CoverageStart = s.LostAt
			}
		}
		for _, e := range s.Events {
			if !q.Allows(e) || e.FinishedAt.Before(q.Start) || !e.FinishedAt.Before(q.End) {
				continue
			}
			index := int(e.FinishedAt.Sub(q.Start) / q.Step)
			if index >= len(out.Intervals) {
				out.Partial = true
				continue
			}
			if !e.Stateless {
				keys[e.IdentityHash] = true
			}
			bucket := &out.Intervals[index]
			bucket.Completed++
			bucket.DurationMS += e.DurationMS
			out.Completed++
			out.DurationMS += e.DurationMS
			out.Recent = append(out.Recent, e)
			if e.Reason != "" {
				bucket.Failed++
				out.Failed++
				out.Failures = append(out.Failures, e)
			}
		}
	}
	out.ExecutingWorkspaces = len(keys)
	Trim(&out)
	return out
}

func Trim(out *sandbox.Insights) {
	for _, rows := range []*[]sandbox.Execution{&out.Recent, &out.Failures} {
		events := *rows
		sort.SliceStable(events, func(i, j int) bool { return events[i].FinishedAt.After(events[j].FinishedAt) })
		*rows = events[:min(len(events), 50)]
	}
}

// Merge sums counts and durations, so large and small workers are weighted
// by execution count rather than averaging their success rates.
func (q Query) Merge(out *sandbox.Insights, node string, part *sandbox.Insights) {
	if part == nil || len(part.Intervals) != len(out.Intervals) {
		out.Partial = true
		return
	}
	if part.CoverageStart.After(out.CoverageStart) {
		out.CoverageStart = part.CoverageStart
	}
	out.Partial = out.Partial || part.Partial
	out.Completed += part.Completed
	out.Failed += part.Failed
	out.DurationMS += part.DurationMS
	out.ExecutingWorkspaces += part.ExecutingWorkspaces
	for i, v := range part.Intervals {
		out.Intervals[i].Completed += v.Completed
		out.Intervals[i].Failed += v.Failed
		out.Intervals[i].DurationMS += v.DurationMS
	}
	appendRows := func(dst *[]sandbox.Execution, src []sandbox.Execution) {
		for _, e := range src {
			if q.Allows(e) {
				e.NodeID = node
				*dst = append(*dst, e)
			}
		}
	}
	appendRows(&out.Recent, part.Recent)
	appendRows(&out.Failures, part.Failures)
	if q.Machines {
		for _, m := range part.Machines {
			m.NodeID = node
			out.Machines = append(out.Machines, m)
		}
	}
	Trim(out)
}
