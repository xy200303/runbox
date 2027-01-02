package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	"github.com/xy200303/runbox/internal/daemon/module/cluster/dto"
	policycontract "github.com/xy200303/runbox/internal/daemon/module/policy/contract"
	poolcontract "github.com/xy200303/runbox/internal/daemon/module/pool/contract"
	transfercontract "github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	"github.com/xy200303/runbox/internal/shared/monitor"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func collectProbe(
	ctx context.Context,
	client http.Client,
	host transfercontract.WorkspaceHost,
	identities authcontract.IdentityDirectory,
	policy policycontract.Gateway,
	pool poolcontract.Manager,
	leases *sync.Map,
	p dto.Probe,
) dto.Report {
	switch p.Kind {
	case "insights":
		if p.Query == nil || p.Query.Step < time.Minute || !p.Query.Start.Before(p.Query.End) {
			return dto.Report{Failed: true}
		}
		result := p.Query.Collect(ctx, host.History(), pool, policy.Admission().Snapshot().Volume(host.WorkspacesDir()))
		return dto.Report{Insights: &result}
	case "workspace_file":
		if p.File == nil || !sandbox.ValidKey(p.File.Key) {
			return dto.Report{Failed: true}
		}
		if _, ok := leases.Load(p.File.Key); !ok {
			return dto.Report{Missing: true}
		}
		result, err := host.AdminFile(ctx, *p.File)
		if err != nil {
			var apiErr *sandbox.Error
			if errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Status < 500 {
				return dto.Report{FileStatus: apiErr.Status}
			}
			return dto.Report{Failed: true}
		}
		return dto.Report{File: &result}
	case "cleanup":
		if p.RetentionSeconds <= 0 || int64(p.RetentionSeconds) > 9223372036 {
			return dto.Report{Failed: true}
		}
		preview := host.PreviewCleanup(p.RetentionSeconds)
		return dto.Report{Preview: &preview}
	case "stop":
		q := p.Stop
		if q == nil {
			return dto.Report{Failed: true}
		}
		ns, ok := leases.Load(q.Subject)
		if !ok || ns != q.Namespace {
			return dto.Report{Missing: true}
		}
		row, err := host.StopTask(ctx, q.ID, func(ns, key string) bool { return key == q.Subject && ns == q.Namespace })
		if err != nil && pool != nil {
			row, err = pool.StopTask(ctx, q.ID, func(ns, key string) bool { return key == q.Subject && ns == q.Namespace })
		}
		if err != nil {
			if e, ok := err.(*sandbox.Error); ok && e.Status == 404 {
				return dto.Report{Missing: true}
			}
			return dto.Report{Failed: true}
		}
		return dto.Report{Tasks: []sandbox.TaskInfo{row}}
	case "abort", "activate", "retire":
		if p.Migrate == nil {
			return dto.Report{Failed: true}
		}
		x := transfercontract.Migration{ID: p.Migrate.ID, Subject: p.Migrate.Subject}
		if p.Kind == "retire" {
			leases.Delete(x.Subject)
		}
		if err := host.FinishMigration(ctx, x, p.Kind); err != nil {
			return dto.Report{Failed: true, Error: err.Error()}
		}
		return dto.Report{}
	case "migrate":
		if p.Migrate == nil {
			return dto.Report{Failed: true}
		}
		n, err := streamWorkspaceOut(ctx, client, host, pool, *p.Migrate)
		if err != nil {
			if e, ok := err.(*sandbox.Error); ok && e.Status == 404 {
				return dto.Report{Missing: true}
			}
			return dto.Report{Failed: true, Error: err.Error()}
		}
		return dto.Report{MigratedBytes: n}
	case "usage":
		if len(p.Subjects) != 1 {
			return dto.Report{Failed: true}
		}
		key := p.Subjects[0]
		if _, ok := leases.Load(key); !ok {
			return dto.Report{Missing: true}
		}
		return dto.Report{Usage: map[string]dto.Usage{key: {}}}
	case "tasks":
		tasks := host.Tasks(func(string) bool { return true })
		if pool != nil {
			tasks = append(tasks, pool.Tasks(ctx, func(string) bool { return true })...)
		}
		return dto.Report{Tasks: tasks}
	case "identities", "overview", "namespaces":
		_, active, partial := monitor.Live(ctx, policy.Admission(), pool)
		out := map[string]dto.Usage{}
		if p.Kind == "identities" {
			for _, key := range p.Subjects {
				if _, ok := leases.Load(key); ok {
					var seen time.Time
					if identities != nil {
						seen = identities.LastSeen(key)
					}
					out[key] = dto.Usage{Workload: active[key].Workload, Seen: seen}
				}
			}
		} else {
			for key, a := range active {
				out[key] = dto.Usage{Workload: a.Workload}
			}
			if p.Kind == "overview" {
				tasks := host.Tasks(func(string) bool { return true })
				if pool != nil {
					tasks = append(tasks, pool.Tasks(ctx, func(string) bool { return true })...)
				}
				for _, task := range tasks {
					if task.Status == "running" {
						u := out[task.IdentityHash]
						u.Jobs++
						out[task.IdentityHash] = u
					}
				}
			}
		}
		return dto.Report{Usage: out, Partial: partial}
	}
	return dto.Report{Failed: true}
}

func streamWorkspaceOut(ctx context.Context, client http.Client, host transfercontract.WorkspaceHost, pool poolcontract.Manager, order dto.MigrateOrder) (int64, error) {
	x := transfercontract.Migration{ID: order.ID, Subject: order.Subject}
	pr, pw := io.Pipe()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, strings.TrimRight(order.TargetEndpoint, "/")+"/cluster/v1/workspaces/import", pr)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+order.ImportToken)
	req.Header.Set("Content-Type", "application/gzip")
	evict := func() error {
		if pool == nil {
			return nil
		}
		return pool.EvictIdentity(ctx, order.Subject, 0, false)
	}
	type outcome struct {
		n   int64
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		n, err := host.ExportWorkspaceTar(ctx, x, pw, evict)
		_ = pw.CloseWithError(err)
		done <- outcome{n, err}
	}()
	client.Timeout = 2 * time.Minute
	resp, sendErr := client.Do(req)
	_ = pr.Close() // An early rejection may never consume the request body.
	out := <-done
	if resp != nil {
		defer resp.Body.Close()
	}
	if sendErr == nil && resp.StatusCode != http.StatusOK {
		var apiErr sandbox.Error
		_ = json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&apiErr)
		sendErr = fmt.Errorf("destination host returned HTTP %d", resp.StatusCode)
		if apiErr.Message != "" {
			sendErr = &apiErr
		}
	}
	if sendErr == nil && out.err == nil {
		var ack struct{ Imported bool }
		if err := json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&ack); err != nil || !ack.Imported {
			sendErr = errors.New("destination did not confirm staging")
		}
	}
	if sendErr != nil || out.err != nil {
		if out.err == nil {
			sendErr = errors.Join(sendErr, host.FinishMigration(context.WithoutCancel(ctx), x, "abort"))
		}
		return 0, errors.Join(sendErr, out.err)
	}
	return out.n, nil
}
