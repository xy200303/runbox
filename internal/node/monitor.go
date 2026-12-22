package node

import (
	"context"
	"errors"
	"slices"
	"sort"
	"time"

	"gorm.io/gorm"

	"github.com/xy200303/runbox/internal/audit"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/sdk/go"
)

const observationTimeout = 6 * time.Second

func (c *Controller) assigned(ctx context.Context, scope []string) *gorm.DB {
	db := c.db.WithContext(ctx).Model(&Assignment{})
	if scope != nil {
		db = db.Where("namespace IN ?", scope)
	}
	return db
}

type target struct {
	NodeID string
	Epoch  string
}

type sample struct {
	target
	Report
}

// Fan out only to owners of the authorized namespaces. A slow or disconnected
// node leaves its assignments visible but its live counters explicitly unknown.
func (c *Controller) samples(ctx context.Context, queries map[target]Probe) ([]sample, bool) {
	ctx, cancel := context.WithTimeout(ctx, observationTimeout)
	defer cancel()
	results := make(chan sample, len(queries))
	for t, q := range queries {
		go func() {
			report, err := c.request(ctx, t.NodeID, t.Epoch, q)
			if err != nil {
				report = Report{Failed: true}
			}
			results <- sample{target: t, Report: report}
		}()
	}
	var rows []sample
	for range queries {
		row := <-results
		if !row.Failed && !row.Missing {
			rows = append(rows, row)
		}
	}
	return rows, len(rows) != len(queries)
}

// Resolve namespace membership from the controller's own assignments. Never
// trust a Worker's label or allow a report to describe another node's subject.
func (c *Controller) owners(ctx context.Context, scope []string, samples []sample) (map[string]Assignment, error) {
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
	out := make(map[string]Assignment, len(keys))
	for batch := range slices.Chunk(list, 500) {
		var rows []Assignment
		if err := c.assigned(ctx, scope).Where("subject IN ?", batch).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, a := range rows {
			out[a.Subject] = a
		}
	}
	return out, nil
}

func (s sample) owns(a Assignment) bool {
	return a.Subject != "" && a.NodeID == s.NodeID && a.Epoch == s.Epoch
}

func (c *Controller) PreviewCleanup(ctx context.Context, seconds int) (sandbox.CleanupPreview, error) {
	result := sandbox.CleanupPreview{RetentionSeconds: seconds}
	var nodes []Node
	if err := c.db.WithContext(ctx).Select("id", "epoch").Where("status IN ?", []string{Ready, Draining, Checking}).Find(&nodes).Error; err != nil {
		return result, err
	}
	queries := make(map[target]Probe, len(nodes))
	for _, n := range nodes {
		queries[target{n.ID, n.Epoch}] = Probe{Kind: "cleanup", RetentionSeconds: seconds}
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

type Workloads struct {
	Overview   sandbox.Overview
	Namespaces []sandbox.NamespaceInfo
	Tasks      []sandbox.TaskInfo
}

func (c *Controller) Monitor(ctx context.Context, scope []string, kind string) (Workloads, error) {
	var out Workloads
	queries := map[target]Probe{}
	names := map[string]sandbox.NamespaceInfo{}
	if kind == "namespaces" {
		var counts []struct {
			NodeID, Epoch, Namespace string
			Total                    int
		}
		err := c.assigned(ctx, scope).Select("node_id, epoch, namespace, COUNT(*) AS total").Group("node_id, epoch, namespace").Scan(&counts).Error
		if err != nil {
			return out, err
		}
		for _, row := range counts {
			queries[target{row.NodeID, row.Epoch}] = Probe{Kind: kind}
			info := names[row.Namespace]
			info.Namespace = row.Namespace
			info.Identities += row.Total
			names[row.Namespace] = info
		}
	} else {
		var targets []target
		if err := c.assigned(ctx, scope).Distinct("node_id", "epoch").Find(&targets).Error; err != nil {
			return out, err
		}
		for _, t := range targets {
			queries[t] = Probe{Kind: kind}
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
			if info, ok := names[a.Namespace]; ok {
				info.Running += u.Running
				info.Queued += u.Queued
				if u.Running > 0 {
					resource.Accumulate(&info.Usage, u.Consumption)
				}
				names[a.Namespace] = info
			}
		}
		if kind == "tasks" {
			for _, row := range s.Tasks {
				a := owners[row.IdentityHash]
				if task, ok := qualify(row, a); s.owns(a) && ok {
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
	sort.Slice(out.Namespaces, func(i, j int) bool { return out.Namespaces[i].Namespace < out.Namespaces[j].Namespace })
	return out, nil
}

func (c *Controller) Identities(ctx context.Context, scope []string, after string, limit int) (sandbox.IdentityPage, error) {
	out := sandbox.IdentityPage{Identities: []sandbox.IdentityInfo{}}
	var rows []Assignment
	db := c.assigned(ctx, scope)
	if after != "" {
		db = db.Where("subject > ?", after)
	}
	if err := db.Order("subject").Limit(limit + 1).Find(&rows).Error; err != nil {
		return out, err
	}
	if len(rows) > limit {
		out.Next = rows[limit-1].Subject
		rows = rows[:limit]
	}
	queries := map[target]Probe{}
	for _, a := range rows {
		t := target{a.NodeID, a.Epoch}
		q := queries[t]
		q.Kind = "identities"
		q.Subjects = append(q.Subjects, a.Subject)
		queries[t] = q
	}
	samples, partial := c.samples(ctx, queries)
	out.Partial = partial
	byNode := map[target]map[string]Usage{}
	for _, s := range samples {
		byNode[s.target] = s.Usage
	}
	for _, a := range rows {
		u, ok := byNode[target{a.NodeID, a.Epoch}][a.Subject]
		if !ok || u.Running < 0 || u.Queued < 0 {
			u = Usage{}
			ok = false
			out.Partial = true
		}
		out.Identities = append(out.Identities, sandbox.IdentityInfo{NodeID: a.NodeID, Namespace: a.Namespace, IdentityHash: a.Subject, CreatedAt: a.CreatedAt, LastSeenAt: u.Seen, Workload: u.Workload, Unavailable: !ok})
	}
	return out, nil
}

func qualify(row sandbox.TaskInfo, a Assignment) (sandbox.TaskInfo, bool) {
	if a.Subject == "" || row.IdentityHash != a.Subject || row.Namespace != a.Namespace || row.StartedAt.IsZero() {
		return sandbox.TaskInfo{}, false
	}
	if node, _, _, ok := sandbox.TaskReference(row.ID); !ok || node != "" {
		return sandbox.TaskInfo{}, false
	}
	switch row.Status {
	case "running", "succeeded", "failed", "timed_out", "canceled":
	default:
		return sandbox.TaskInfo{}, false
	}
	row.NodeID, row.JobID = a.NodeID, row.ID
	row.ID = a.NodeID + "." + a.Subject + "." + row.ID
	return row, true
}

func (c *Controller) StopTask(ctx context.Context, scope []string, id, actor, requestID string) (sandbox.TaskInfo, error) {
	var empty sandbox.TaskInfo
	node, subject, job, ok := sandbox.TaskReference(id)
	missing := sandbox.NotFound("task not found")
	if !ok || node == "" {
		return empty, missing
	}
	var a Assignment
	err := c.assigned(ctx, scope).Where("subject = ? AND node_id = ?", subject, node).First(&a).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return empty, missing
	}
	if err != nil {
		return empty, err
	}
	event := audit.Event{Actor: actor, RequestID: requestID, Action: "task.stop.request", Target: id}
	if a.Namespace != "" {
		event.Namespaces = []string{a.Namespace}
	}
	if err := audit.Record(c.db.WithContext(ctx), event); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, observationTimeout)
	defer cancel()
	r, err := c.request(ctx, a.NodeID, a.Epoch, Probe{Kind: "stop", Stop: &StopRequest{Subject: subject, Namespace: a.Namespace, ID: job, Actor: actor, Request: requestID}})
	if err != nil {
		return empty, err
	}
	if r.Missing {
		return empty, missing
	}
	if len(r.Tasks) != 1 {
		return empty, notReady()
	}
	task, ok := qualify(r.Tasks[0], a)
	if !ok || task.ID != id || task.Status == "running" {
		return empty, notReady()
	}
	return task, nil
}
