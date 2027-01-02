package service

import (
	"context"
	"strings"

	"github.com/xy200303/runbox/internal/daemon/module/cluster/dto"
	transfercontract "github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func qualifyTask(row sandbox.TaskInfo, a Assignment) (sandbox.TaskInfo, bool) {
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
	row.Group = a.Group
	row.NodeID, row.JobID = a.NodeID, row.ID
	row.ID = a.NodeID + "." + a.Subject + "." + row.ID
	return row, true
}

func (c *Controller) StopTask(ctx context.Context, scope MonitorScope, id, actor, requestID string) (sandbox.TaskInfo, error) {
	var empty sandbox.TaskInfo
	node, subject, job, ok := sandbox.TaskReference(id)
	missing := sandbox.NotFound("task not found")
	if !ok || node == "" {
		return empty, missing
	}
	a, err := c.store.FindScopedAssignment(ctx, scope, subject, node)
	if err != nil {
		return empty, err
	}
	var ns []string
	if a.Namespace != "" {
		ns = []string{a.Namespace}
	}
	if err := c.store.RecordAudit(ctx, actor, requestID, "task.stop.request", id, ns); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, observationTimeout)
	defer cancel()
	r, err := c.request(ctx, a.NodeID, a.Epoch, dto.Probe{
		Kind: "stop",
		Stop: &dto.StopRequest{Subject: subject, Namespace: a.Namespace, ID: job, Actor: actor, Request: requestID},
	})
	if err != nil {
		return empty, err
	}
	if r.Missing {
		return empty, missing
	}
	if len(r.Tasks) != 1 {
		return empty, notReady()
	}
	task, ok := qualifyTask(r.Tasks[0], a)
	if !ok || task.ID != id || task.Status == "running" {
		return empty, notReady()
	}
	return task, nil
}

func (c *Controller) AdminFile(ctx context.Context, scope MonitorScope, req transfercontract.AdminFileRequest, actor, requestID string) (transfercontract.AdminFileResult, error) {
	var empty transfercontract.AdminFileResult
	key := req.Key
	owners, err := c.store.AssignmentsForSubjects(ctx, scope, []string{key})
	if err != nil {
		return empty, err
	}
	a, ok := owners[key]
	if !ok {
		return empty, sandbox.NotFound("workspace not found")
	}
	var ns []string
	if a.Namespace != "" {
		ns = []string{a.Namespace}
	}
	if req.Transfer != nil && a.NodeID != c.localNodeID {
		node, err := c.store.GetNode(ctx, a.NodeID)
		if err != nil || node.Epoch != a.Epoch || node.Endpoint == "" || (node.Status != Ready && node.Status != Draining) {
			return empty, notReady()
		}
		req.Transfer.Endpoint = node.Endpoint
	}
	if err := c.store.RecordAudit(ctx, actor, requestID, req.Action(), key, ns); err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, observationTimeout)
	defer cancel()
	r, err := c.request(ctx, a.NodeID, a.Epoch, dto.Probe{Kind: "workspace_file", File: &req})
	if err != nil || r.Failed {
		return empty, sandbox.NewError(503, "unavailable", "workspace node unavailable")
	}
	switch r.FileStatus {
	case 400:
		return empty, sandbox.BadRequest("invalid workspace path")
	case 403:
		return empty, sandbox.Forbidden("workspace permission denied")
	case 409:
		return empty, sandbox.NewError(409, "conflict", "workspace busy")
	case 413:
		return empty, sandbox.TooLarge("file exceeds the editor limit")
	case 415:
		return empty, sandbox.UnsupportedMediaType("expected UTF-8 text without NUL bytes")
	}
	if r.Missing || r.File == nil {
		return empty, sandbox.NotFound("workspace path not found")
	}
	if req.Transfer != nil {
		if r.File.Transfer == nil || !strings.HasPrefix(r.File.Transfer.URL, req.Transfer.Endpoint+"/v1/path?") {
			return empty, notReady()
		}
		return transfercontract.AdminFileResult{Transfer: r.File.Transfer}, nil
	}
	return *r.File, nil
}
