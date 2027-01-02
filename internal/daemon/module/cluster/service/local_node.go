package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	"github.com/xy200303/runbox/internal/daemon/module/cluster/contract"
	"github.com/xy200303/runbox/internal/daemon/module/cluster/dto"
	policycontract "github.com/xy200303/runbox/internal/daemon/module/policy/contract"
	poolcontract "github.com/xy200303/runbox/internal/daemon/module/pool/contract"
	transfercontract "github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/caller"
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
