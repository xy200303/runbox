package service

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	assetscontract "github.com/xy200303/runbox/internal/daemon/module/assets/contract"
	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	"github.com/xy200303/runbox/internal/daemon/module/cluster/contract"
	"github.com/xy200303/runbox/internal/daemon/module/cluster/dto"
	policycontract "github.com/xy200303/runbox/internal/daemon/module/policy/contract"
	poolcontract "github.com/xy200303/runbox/internal/daemon/module/pool/contract"
	transfercontract "github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/caller"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/monitor"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// LocalNode embeds an in-process compute node inside a cluster Server host.
type LocalNode struct {
	ctrl       *Controller
	host       transfercontract.WorkspaceHost
	identities authcontract.IdentityDirectory
	policy     policycontract.Gateway
	pool       poolcontract.Manager
	client     http.Client
	nodeID     string
	epoch      string
	volumeID   string
	endpoint   string
	root       string
	boot       string
	version    string
	features   map[string]bool
	leases     sync.Map
}

var _ contract.NodeAuthorizer = (*LocalNode)(nil)

func (c *Controller) EnableLocalNode(
	ctx context.Context,
	advertiseURL string,
	schedulable bool,
	host transfercontract.WorkspaceHost,
	identities authcontract.IdentityDirectory,
	pool poolcontract.Manager,
	features map[string]bool,
	root, version string,
) (*LocalNode, error) {
	if advertiseURL == "" {
		advertiseURL = c.url
	}
	volumeID := host.VolumeID()
	defaultID := "node_primary_" + volumeID[:12]
	leaseUntil := time.Now().UTC().Add(leaseDuration)
	n, err := c.store.UpsertLocalNode(ctx, volumeID, defaultID, advertiseURL, version, features, schedulable, leaseUntil)
	if err != nil {
		return nil, err
	}

	ln := &LocalNode{
		ctrl:       c,
		host:       host,
		identities: identities,
		policy:     c.policy,
		pool:       pool,
		client:     http.Client{Timeout: 2 * time.Minute},
		nodeID:     n.ID,
		epoch:      n.Epoch,
		volumeID:   volumeID,
		endpoint:   advertiseURL,
		root:       root,
		boot:       rand.Text(),
		version:    version,
		features:   features,
	}
	c.localNodeID = n.ID
	c.localHandler = ln.handleProbe

	ln.adoptUnassignedLocalIdentities(ctx)
	if err := ln.beatOnce(ctx); err != nil {
		return nil, err
	}
	return ln, nil
}

func (l *LocalNode) NodeID() string { return l.nodeID }
func (l *LocalNode) Ready() bool    { return true }

func (l *LocalNode) adoptUnassignedLocalIdentities(ctx context.Context) {
	if l.identities == nil {
		return
	}
	existing, err := l.identities.AllIdentities()
	if err != nil || len(existing) == 0 {
		return
	}
	rows := make([]Assignment, 0, len(existing))
	for _, id := range existing {
		ns := ""
		if id.Namespace != nil {
			ns = *id.Namespace
		}
		rows = append(rows, Assignment{
			Subject: id.Key, Group: l.identities.LookupGroup(id.Key),
			Namespace: ns,
			NodeID:    l.nodeID,
			Epoch:     l.epoch,
			Delivery:  rand.Text(),
			Receipt:   l.boot,
		})
	}
	for _, a := range l.ctrl.store.AdoptAssignments(ctx, rows) {
		l.leases.Store(a.Subject, a.Namespace)
	}
}

func (l *LocalNode) Run(ctx context.Context, log *slog.Logger) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-l.ctrl.signal(l.nodeID):
			_ = l.beatOnce(ctx)
		case <-ticker.C:
			if err := l.beatOnce(ctx); err != nil && ctx.Err() == nil && log != nil {
				log.Warn("local server node sync failed", "error", err)
			}
		}
	}
}

func (l *LocalNode) beatOnce(ctx context.Context) error {
	now := time.Now().UTC()
	expires := now.Add(leaseDuration)
	gateway := l.policy.Admission()
	snap := gateway.Snapshot()
	healthy := l.host.Ready(ctx) == nil
	signing := l.ctrl.signer.Load()

	var revs []string
	if l.ctrl.tokens != nil {
		revs, _ = l.ctrl.tokens.ActiveRevokedIDs(ctx, now.Add(-accessLifetime-time.Minute))
	}
	var poolStats *sandbox.PoolStats
	if l.pool != nil {
		current := l.pool.Load()
		snap.Running += current.Running
		snap.Queued += current.Queued
		ps := l.pool.Stats()
		poolStats = &ps
	}

	n, err := l.ctrl.store.SaveLocalNodeBeat(ctx, l.nodeID, l.version, l.features, healthy, expires)
	if err != nil {
		return err
	}
	// Existing local directories are adopted at startup. Replaying all
	// identities here would re-grant leases while moves are completing.
	if n.Epoch != l.epoch {
		return notReady()
	}

	pending, err := l.ctrl.store.PendingAssignments(ctx, l.nodeID, l.epoch, l.boot, 256)
	if err != nil {
		return err
	}
	for _, a := range pending {
		scope := admission.Scope{Namespace: a.Namespace, Key: a.Subject}
		rules := l.policy.RulesFor(scope)
		gateway.Publish(scope, rules)
		if l.pool != nil {
			l.pool.PublishPolicy(ctx, scope, rules)
		}
		l.leases.Store(a.Subject, a.Namespace)
		_ = l.ctrl.store.AckLocalAssignment(ctx, a.Subject, l.nodeID, l.boot, false)
	}

	hb := liveNode{
		Heartbeat: dto.Heartbeat{
			KeyID:       signing.id,
			Revocations: revocationDigest(revs),
			ClusterID:   l.ctrl.id,
			VolumeID:    l.volumeID,
			Endpoint:    l.endpoint,
			Epoch:       l.epoch,
			Boot:        l.boot,
			Version:     l.version,
			Features:    l.features,
			Healthy:     healthy,
			Volume:      snap.Volume(l.root),
			Container:   admission.Container(),
			Pool:        poolStats,
			Gateway:     snap,
		},
		Last: now,
	}
	raw, err := json.Marshal(hb)
	if err != nil {
		return err
	}
	return l.ctrl.cache.Put(ctx, "heartbeat:"+l.nodeID, string(raw), heartbeatTTL)
}

func (l *LocalNode) currentSnapshot(ctx context.Context) *snapshot {
	signing := l.ctrl.signer.Load()
	now := time.Now().UTC()
	var revs []string
	if l.ctrl.tokens != nil {
		revs, _ = l.ctrl.tokens.ActiveRevokedIDs(ctx, now.Add(-accessLifetime-time.Minute))
	}
	revMap := make(map[string]bool, len(revs))
	for _, id := range revs {
		revMap[id] = true
	}
	return &snapshot{
		keyID:      signing.id,
		key:        signing.key.Public().(ed25519.PublicKey),
		prior:      signing.prior,
		priorUntil: signing.until,
		until:      now.Add(leaseDuration),
		revoked:    revMap,
		ready:      true,
	}
}

func (l *LocalNode) Authorize(ctx context.Context, raw string) (context.Context, authcontract.Token, error) {
	state := l.currentSnapshot(ctx)
	member := dto.Membership{ClusterID: l.ctrl.id, NodeID: l.nodeID, Epoch: l.epoch}
	p, err := verifyJWT(raw, "worker_access", state, member, l.volumeID)
	if err != nil {
		return ctx, authcontract.Token{}, err
	}
	if state.revoked[p.Parent] {
		return ctx, authcontract.Token{}, sandbox.Unauthorized("inactive worker grant")
	}
	if !p.Stateless {
		if _, ok := l.leases.Load(p.Subject); !ok {
			a, err := l.ctrl.store.GetNodeAssignment(ctx, p.Subject, l.nodeID)
			if err != nil || a.Namespace != p.Namespace {
				return ctx, authcontract.Token{}, sandbox.Unauthorized("inactive worker grant")
			}
			l.leases.Store(p.Subject, p.Namespace)
		}
	}
	ctx, err = caller.WithVerifiedGroup(ctx, p.Subject, p.Group, p.Namespace, 0)
	if err != nil {
		return ctx, authcontract.Token{}, err
	}
	ctx = caller.WithRouteHints(ctx, p.Isolation, p.Stateless)
	grant := authcontract.Grant{Purpose: authcontract.Business, Permissions: p.Permissions, ExpiresAt: &p.ExpiresAt.Time}
	if p.Namespace != "" {
		grant.Namespaces = []string{p.Namespace}
	}
	return ctx, authcontract.Token{ID: p.Parent, Digest: p.Parent, Grant: grant}, nil
}

func (l *LocalNode) AuthorizeImport(ctx context.Context, raw string) (transfercontract.Migration, error) {
	state := l.currentSnapshot(ctx)
	member := dto.Membership{ClusterID: l.ctrl.id, NodeID: l.nodeID, Epoch: l.epoch}
	p, err := verifyJWT(raw, "workspace_import", state, member, l.volumeID)
	if err != nil {
		return transfercontract.Migration{}, err
	}
	return transfercontract.Migration{ID: p.ID, Subject: p.Subject, Group: p.Group, Namespace: p.Namespace}, nil
}

func (l *LocalNode) CheckTransfer(ctx context.Context, parent, subject, namespace string) error {
	state := l.currentSnapshot(ctx)
	if state.revoked[parent] {
		return sandbox.Unauthorized("inactive transfer grant")
	}
	a, err := l.ctrl.store.GetNodeAssignment(ctx, subject, l.nodeID)
	if err != nil || a.Namespace != namespace {
		return sandbox.Unauthorized("inactive transfer grant")
	}
	return nil
}

func (l *LocalNode) handleProbe(ctx context.Context, epoch string, p dto.Probe) (dto.Report, error) {
	if epoch != l.epoch {
		return dto.Report{Failed: true}, nil
	}
	return collectProbe(ctx, l.client, l.host, l.identities, l.policy, l.pool, &l.leases, p), nil
}

// Worker joins a remote cluster Server and renews leases via outbound heartbeats.
type Worker struct {
	assets     assetscontract.Replica
	assetSync  atomic.Bool
	assetLog   *slog.Logger
	local      LocalMember
	client     http.Client
	host       transfercontract.WorkspaceHost
	identities authcontract.IdentityDirectory
	policy     policycontract.Gateway
	pool       poolcontract.Manager
	root       string
	boot       string
	version    string
	features   map[string]bool
	current    atomic.Pointer[snapshot]
	leases     sync.Map
	reports    sync.WaitGroup
}

var _ contract.NodeAuthorizer = (*Worker)(nil)

func OpenWorker(
	ctx context.Context,
	store WorkerStore,
	host transfercontract.WorkspaceHost,
	identities authcontract.IdentityDirectory,
	policy policycontract.Gateway,
	opts config.Config,
	features map[string]bool,
) (*Worker, error) {
	if identities != nil && identities.HasTokensTable(ctx) {
		return nil, errors.New("cannot start a worker on a standalone authentication volume")
	}
	w := &Worker{
		host:       host,
		identities: identities,
		policy:     policy,
		root:       opts.Root,
		features:   features,
		version:    opts.Version,
		boot:       rand.Text(),
		client: http.Client{
			Timeout:       9 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	volume := host.VolumeID()
	existingMember, existing, err := store.LoadMember(ctx)
	if err != nil {
		return nil, err
	}
	if existing {
		if existingMember.Controller != opts.ControllerURL || existingMember.Endpoint != opts.AdvertiseURL || existingMember.VolumeID != volume || existingMember.NodeToken == "" || !sandbox.ValidNamespace(existingMember.NodeID) {
			return nil, errors.New("saved worker identity does not match controller, endpoint or volume")
		}
		w.local = existingMember
		return w, nil
	}
	if opts.JoinToken == "" {
		return nil, errors.New("RUNBOX_JOIN_TOKEN is required for first worker registration")
	}
	req := dto.Registration{Endpoint: opts.AdvertiseURL, VolumeID: volume, Version: opts.Version, Features: features}
	var mem dto.Membership
	if err := w.post(ctx, opts.ControllerURL, "/cluster/v1/nodes/join", opts.JoinToken, req, &mem); err != nil {
		return nil, fmt.Errorf("register worker: %w", err)
	}
	if !sandbox.ValidNamespace(mem.NodeID) || mem.NodeToken == "" || mem.ClusterID == "" || mem.Epoch == "" {
		return nil, errors.New("incomplete node registration")
	}
	w.local = LocalMember{
		ClusterID:  mem.ClusterID,
		NodeID:     mem.NodeID,
		NodeToken:  mem.NodeToken,
		Epoch:      mem.Epoch,
		Controller: opts.ControllerURL,
		Endpoint:   opts.AdvertiseURL,
		VolumeID:   volume,
	}
	if err := store.SaveMember(ctx, w.local); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *Worker) SetPool(p poolcontract.Manager) { w.pool = p }

func (w *Worker) Ready() bool {
	s := w.current.Load()
	return s != nil && s.ready && time.Now().Before(s.until)
}

func (w *Worker) post(ctx context.Context, base, path, token string, body, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(data))
	if err != nil {
		return errors.New("invalid controller endpoint")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.client.Do(req)
	if err != nil {
		return errors.New("controller connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("controller returned HTTP %d", resp.StatusCode)
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out) != nil {
		return errors.New("malformed controller response")
	}
	return nil
}

func (w *Worker) sync(ctx, lifecycle context.Context, received []dto.Acknowledgement) ([]dto.Acknowledgement, time.Duration, error) {
	state := w.current.Load()
	gateway := w.policy.Admission()
	limits := gateway.Snapshot()
	healthy := state != nil && w.host.Ready(ctx) == nil
	var poolStats *sandbox.PoolStats
	if w.pool != nil {
		current := w.pool.Load()
		limits.Running += current.Running
		limits.Queued += current.Queued
		ps := w.pool.Stats()
		poolStats = &ps
	}
	req := dto.Heartbeat{
		ClusterID: w.local.ClusterID,
		Endpoint:  w.local.Endpoint,
		VolumeID:  w.local.VolumeID,
		Epoch:     w.local.Epoch,
		Boot:      w.boot,
		Version:   w.version,
		Features:  w.features,
		Healthy:   healthy,
		Gateway:   limits,
		Volume:    limits.Volume(w.root),
		Container: admission.Container(),
		Pool:      poolStats,
		Received:  received,
	}
	if state != nil {
		req.KeyID = state.keyID
		req.Revocations = state.revocations
	}
	var pol dto.Policy
	if err := w.post(ctx, w.local.Controller, "/cluster/v1/nodes/"+w.local.NodeID+"/heartbeat", w.local.NodeToken, req, &pol); err != nil {
		return received, 0, err
	}
	if pol.Status == Pending {
		return nil, time.Second, nil
	}
	if pol.Status != Checking && pol.Status != Ready && pol.Status != Draining {
		return nil, 0, errors.New("invalid node status")
	}
	if len(pol.PublicKey) != ed25519.PublicKeySize || !pol.Expires.After(time.Now()) || pol.Expires.After(time.Now().Add(leaseDuration+5*time.Second)) {
		return nil, 0, errors.New("invalid node lease or clock skew")
	}
	if limits.Limits != pol.Limits {
		if err := gateway.Configure(pol.Limits); err != nil {
			return nil, 0, err
		}
	}
	next := &snapshot{
		keyID:       digest(string(pol.PublicKey)),
		prior:       pol.PriorKey,
		priorUntil:  pol.PriorUntil,
		revocations: revocationDigest(pol.Revoked),
		until:       pol.Expires,
		key:         pol.PublicKey,
		ready:       healthy && (pol.Status == Ready || pol.Status == Draining),
		revoked:     map[string]bool{},
	}
	for _, id := range pol.Revoked {
		next.revoked[id] = true
	}
	ack := make([]dto.Acknowledgement, 0, len(pol.Leases))
	for _, a := range pol.Leases {
		if a.NodeID != w.local.NodeID || a.Epoch != w.local.Epoch || !sandbox.ValidKey(a.Subject) || (a.Namespace != "" && !sandbox.ValidNamespace(a.Namespace)) {
			return nil, 0, errors.New("invalid assignment from controller")
		}
		for k, v := range a.Rules {
			if err := admission.ValidateField(k, v); err != nil {
				return nil, 0, errors.New("invalid assignment limits")
			}
		}
		scope := admission.Scope{Namespace: a.Namespace, Key: a.Subject}
		gateway.Publish(scope, a.Rules)
		if w.pool != nil {
			w.pool.PublishPolicy(ctx, scope, a.Rules)
		}
		w.leases.Store(a.Subject, a.Namespace)
		group := ""
		if w.identities != nil {
			if _, ok := w.identities.Lookup(a.Subject); ok {
				group = w.identities.LookupGroup(a.Subject)
			}
		}
		ack = append(ack, dto.Acknowledgement{Subject: a.Subject, Delivery: a.Delivery, Group: group})
	}
	w.refreshAssets(lifecycle, pol.Assets)
	w.current.Store(next)
	for _, probe := range pol.Probes {
		p := probe
		w.reports.Go(func() { w.report(lifecycle, p) })
	}
	if !healthy && state != nil {
		return ack, time.Second, nil
	}
	return ack, 0, nil
}

func (w *Worker) report(parent context.Context, p dto.Probe) {
	state := w.current.Load()
	if state == nil || !state.ready || !sandbox.ValidNamespace(p.ID) || !time.Now().Before(p.Until) {
		return
	}
	deadline := p.Until
	if p.Migrate == nil && state.until.Before(deadline) {
		deadline = state.until
	}
	ctx, cancel := context.WithDeadline(parent, deadline)
	defer cancel()
	r := collectProbe(ctx, w.client, w.host, w.identities, w.policy, w.pool, &w.leases, p)
	var ack struct{}
	_ = w.post(ctx, w.local.Controller, "/cluster/v1/nodes/"+w.local.NodeID+"/observations/"+p.ID, w.local.NodeToken, r, &ack)
}

func (w *Worker) Run(ctx context.Context, log *slog.Logger) error {
	defer w.client.CloseIdleConnections()
	defer w.reports.Wait()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	delay := time.Duration(0)
	backoff := time.Second
	var received []dto.Acknowledgement
	for ctx.Err() == nil {
		turn := ctx
		cancel := func() {}
		if s := w.current.Load(); s != nil {
			if !time.Now().Before(s.until) {
				w.current.Store(nil)
				return errors.New("worker lease expired")
			}
			turn, cancel = context.WithDeadline(ctx, s.until)
		}
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-turn.Done():
				cancel()
				continue
			}
		}
		var err error
		received, delay, err = w.sync(turn, ctx, received)
		cancel()
		if err != nil && ctx.Err() == nil {
			if log != nil {
				log.Warn("worker heartbeat failed", "reason", err.Error())
			}
			delay = backoff
			backoff = min(5*time.Second, backoff*2)
		} else {
			backoff = time.Second
		}
	}
	return nil
}

func (w *Worker) memberDTO() dto.Membership {
	return dto.Membership{
		ClusterID: w.local.ClusterID,
		NodeID:    w.local.NodeID,
		NodeToken: w.local.NodeToken,
		Epoch:     w.local.Epoch,
	}
}

func (w *Worker) Authorize(ctx context.Context, raw string) (context.Context, authcontract.Token, error) {
	state := w.current.Load()
	if state == nil || !state.ready || !time.Now().Before(state.until) {
		return ctx, authcontract.Token{}, notReady()
	}
	p, err := verifyJWT(raw, "worker_access", state, w.memberDTO(), w.local.VolumeID)
	if err != nil {
		return ctx, authcontract.Token{}, err
	}
	if state.revoked[p.Parent] {
		return ctx, authcontract.Token{}, sandbox.Unauthorized("inactive worker grant")
	}
	if !p.Stateless {
		ns, ok := w.leases.Load(p.Subject)
		if !ok || ns != p.Namespace {
			return ctx, authcontract.Token{}, sandbox.Unauthorized("inactive worker grant")
		}
	}
	ctx, err = caller.WithVerifiedGroup(ctx, p.Subject, p.Group, p.Namespace, 0)
	if err != nil {
		return ctx, authcontract.Token{}, err
	}
	ctx = caller.WithRouteHints(ctx, p.Isolation, p.Stateless)
	grant := authcontract.Grant{Purpose: authcontract.Business, Permissions: p.Permissions, ExpiresAt: &p.ExpiresAt.Time}
	if p.Namespace != "" {
		grant.Namespaces = []string{p.Namespace}
	}
	return ctx, authcontract.Token{ID: p.Parent, Digest: p.Parent, Grant: grant}, nil
}

func (w *Worker) AuthorizeImport(_ context.Context, raw string) (transfercontract.Migration, error) {
	state := w.current.Load()
	if state == nil || !state.ready || !time.Now().Before(state.until) {
		return transfercontract.Migration{}, notReady()
	}
	p, err := verifyJWT(raw, "workspace_import", state, w.memberDTO(), w.local.VolumeID)
	if err != nil {
		return transfercontract.Migration{}, err
	}
	return transfercontract.Migration{ID: p.ID, Subject: p.Subject, Group: p.Group, Namespace: p.Namespace}, nil
}

func (w *Worker) CheckTransfer(_ context.Context, parent, subject, namespace string) error {
	s := w.current.Load()
	ns, ok := w.leases.Load(subject)
	if s == nil || !s.ready || !time.Now().Before(s.until) || !ok || ns != namespace || s.revoked[parent] {
		return sandbox.Unauthorized("inactive transfer grant")
	}
	return nil
}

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
