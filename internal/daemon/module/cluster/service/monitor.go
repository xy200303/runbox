package service

import (
	"context"
	"sort"
	"time"

	"github.com/xy200303/runbox/internal/daemon/module/cluster/contract"
	"github.com/xy200303/runbox/internal/daemon/module/cluster/dto"
	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/monitor"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type sample struct {
	NodeEpochTarget
	dto.Report
}

func (s sample) owns(a Assignment) bool {
	return a.Subject != "" && a.NodeID == s.NodeID && a.Epoch == s.Epoch
}

func (c *Controller) samples(ctx context.Context, queries map[NodeEpochTarget]dto.Probe) ([]sample, bool) {
	ctx, cancel := context.WithTimeout(ctx, observationTimeout)
	defer cancel()
	results := make(chan sample, len(queries))
	for t, q := range queries {
		go func(target NodeEpochTarget, query dto.Probe) {
			report, err := c.request(ctx, target.NodeID, target.Epoch, query)
			if err != nil {
				report = dto.Report{Failed: true}
			}
			results <- sample{NodeEpochTarget: target, Report: report}
		}(t, q)
	}
	var rows []sample
	partial := false
	for range queries {
		row := <-results
		partial = partial || row.Partial
		if !row.Failed && !row.Missing {
			rows = append(rows, row)
		}
	}
	return rows, partial || len(rows) != len(queries)
}

func (c *Controller) owners(ctx context.Context, scope MonitorScope, samples []sample) (map[string]Assignment, error) {
	keys := make(map[string]bool)
	for _, s := range samples {
		for k := range s.Usage {
			if sandbox.ValidKey(k) {
				keys[k] = true
			}
		}
		for _, task := range s.Tasks {
			if sandbox.ValidKey(task.IdentityHash) {
				keys[task.IdentityHash] = true
			}
		}
	}
	list := make([]string, 0, len(keys))
	for k := range keys {
		list = append(list, k)
	}
	return c.store.AssignmentsForSubjects(ctx, scope, list)
}

func (c *Controller) PreviewCleanup(ctx context.Context, seconds int) (sandbox.CleanupPreview, error) {
	result := sandbox.CleanupPreview{RetentionSeconds: seconds}
	nodes, err := c.store.ListMonitorNodes(ctx)
	if err != nil {
		return result, err
	}
	queries := make(map[NodeEpochTarget]dto.Probe, len(nodes))
	for _, n := range nodes {
		queries[NodeEpochTarget{n.ID, n.Epoch}] = dto.Probe{Kind: "cleanup", RetentionSeconds: seconds}
	}
	reports, partial := c.samples(ctx, queries)
	result.Partial = partial
	for _, r := range reports {
		p := r.Preview
		if p == nil || p.RetentionSeconds != seconds || p.Eligible < 0 || p.Active < 0 || p.Eligible > 100001 || p.Active > 100001 {
			result.Partial = true
			continue
		}
		result.Eligible += p.Eligible
		result.Active += p.Active
	}
	return result, nil
}

func (c *Controller) Monitor(ctx context.Context, scope MonitorScope, kind string) (contract.MonitorResult, error) {
	var out contract.MonitorResult
	queries := map[NodeEpochTarget]dto.Probe{}
	type groupNS struct{ group, namespace string }
	names := map[groupNS]sandbox.NamespaceInfo{}
	if kind == "namespaces" {
		counts, err := c.store.NamespaceAssignmentCounts(ctx, scope)
		if err != nil {
			return out, err
		}
		for _, row := range counts {
			queries[NodeEpochTarget{row.NodeID, row.Epoch}] = dto.Probe{Kind: kind}
			info := names[groupNS{row.GroupName, row.Namespace}]
			info.Group = row.GroupName
			info.Namespace = row.Namespace
			info.Identities += row.Total
			names[groupNS{row.GroupName, row.Namespace}] = info
		}
	} else {
		targets, err := c.store.DistinctAssignedTargets(ctx, scope)
		if err != nil {
			return out, err
		}
		for _, t := range targets {
			queries[t] = dto.Probe{Kind: kind}
		}
	}
	samples, partial := c.samples(ctx, queries)
	owners, err := c.owners(ctx, scope, samples)
	if err != nil {
		return out, err
	}
	out.Overview = sandbox.Overview{Partial: partial, ObservedAt: time.Now().UTC()}
	out.Tasks = []sandbox.TaskInfo{}
	for _, s := range samples {
		for k, u := range s.Usage {
			a := owners[k]
			if !s.owns(a) || u.Running < 0 || u.Queued < 0 || u.Jobs < 0 {
				continue
			}
			out.Overview.Running += u.Running
			out.Overview.Queued += u.Queued
			out.Overview.RunningJobs += u.Jobs
			if u.Running > 0 {
				out.Overview.ActiveIdentities++
			}
			if info, ok := names[groupNS{a.Group, a.Namespace}]; ok {
				info.Running += u.Running
				info.Queued += u.Queued
				if u.Running > 0 {
					admission.Accumulate(&info.Usage, u.Consumption)
				}
				names[groupNS{a.Group, a.Namespace}] = info
			}
		}
		if kind == "tasks" {
			for _, row := range s.Tasks {
				a := owners[row.IdentityHash]
				if task, ok := qualifyTask(row, a); s.owns(a) && ok {
					out.Tasks = append(out.Tasks, task)
				}
			}
		}
	}
	sort.Slice(out.Tasks, func(i, j int) bool { return out.Tasks[i].StartedAt.After(out.Tasks[j].StartedAt) })
	out.Namespaces = make([]sandbox.NamespaceInfo, 0, len(names))
	for _, info := range names {
		out.Namespaces = append(out.Namespaces, info)
	}
	sort.Slice(out.Namespaces, func(i, j int) bool {
		if out.Namespaces[i].Group != out.Namespaces[j].Group {
			return out.Namespaces[i].Group < out.Namespaces[j].Group
		}
		return out.Namespaces[i].Namespace < out.Namespaces[j].Namespace
	})
	return out, nil
}

func (c *Controller) Identities(ctx context.Context, scope MonitorScope, after string, limit int) (sandbox.IdentityPage, error) {
	out := sandbox.IdentityPage{Identities: []sandbox.IdentityInfo{}}
	rows, err := c.store.AssignmentPage(ctx, scope, after, limit+1)
	if err != nil {
		return out, err
	}
	if len(rows) > limit {
		out.Next = rows[limit-1].Subject
		rows = rows[:limit]
	}
	queries := map[NodeEpochTarget]dto.Probe{}
	for _, a := range rows {
		t := NodeEpochTarget{a.NodeID, a.Epoch}
		q := queries[t]
		q.Kind = "identities"
		q.Subjects = append(q.Subjects, a.Subject)
		queries[t] = q
	}
	samples, partial := c.samples(ctx, queries)
	out.Partial = partial
	byNode := map[NodeEpochTarget]map[string]dto.Usage{}
	for _, s := range samples {
		byNode[s.NodeEpochTarget] = s.Usage
	}
	for _, a := range rows {
		u, ok := byNode[NodeEpochTarget{a.NodeID, a.Epoch}][a.Subject]
		if !ok || u.Running < 0 || u.Queued < 0 {
			u = dto.Usage{}
			ok = false
			out.Partial = true
		}
		out.Identities = append(out.Identities, sandbox.IdentityInfo{
			Group:        a.Group,
			NodeID:       a.NodeID,
			Namespace:    a.Namespace,
			IdentityHash: a.Subject,
			CreatedAt:    a.CreatedAt,
			LastSeenAt:   u.Seen,
			Workload:     u.Workload,
			Unavailable:  !ok,
		})
	}
	return out, nil
}

func (c *Controller) Insights(ctx context.Context, q monitor.Query) (sandbox.Insights, error) {
	scope := MonitorScope{Groups: q.Groups, Namespaces: q.Namespaces}
	out := q.Empty()
	rows, err := c.store.NamespaceAssignmentCounts(ctx, scope)
	if err != nil {
		return out, err
	}
	targets := map[NodeEpochTarget]dto.Probe{}
	for _, r := range rows {
		out.Workspaces += r.Total
		targets[NodeEpochTarget{r.NodeID, r.Epoch}] = dto.Probe{Kind: "insights", Query: &q}
	}
	if q.Machines {
		nodes, err := c.store.ListMonitorNodes(ctx)
		if err != nil {
			return out, err
		}
		for _, n := range nodes {
			targets[NodeEpochTarget{n.ID, n.Epoch}] = dto.Probe{Kind: "insights", Query: &q}
		}
	}
	samples, partial := c.samples(ctx, targets)
	out.Partial = partial
	for _, s := range samples {
		q.Merge(&out, s.NodeID, s.Insights)
	}
	sort.Slice(out.Machines, func(i, j int) bool { return out.Machines[i].NodeID < out.Machines[j].NodeID })
	return out, nil
}
