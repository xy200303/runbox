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
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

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
