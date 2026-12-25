package node

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/identity"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/internal/runner"
	"github.com/xy200303/runbox/sdk/go"
)

// LocalNode embeds an in-process execution & fast-file host inside a Primary
// controller so single-host and small SQLite clusters need no second daemon.
type LocalNode struct {
	ctrl     *Controller
	runner   *runner.Runner
	pool     PoolBridge
	client   http.Client
	nodeID   string
	epoch    string
	volumeID string
	endpoint string
	root     string
	boot     string
	version  string
	features map[string]bool
	leases   sync.Map
}

// EnableLocalNode registers or restores the Primary host's built-in compute node.
func (c *Controller) EnableLocalNode(
	ctx context.Context,
	advertiseURL string,
	schedulable bool,
	r *runner.Runner,
	p PoolBridge,
	features map[string]bool,
	root, version string,
) (*LocalNode, error) {
	if advertiseURL == "" {
		advertiseURL = c.url
	}
	volumeID := r.State().VolumeID()
	nodeID := "node_primary_" + volumeID[:12]

	var n Node
	err := c.db.WithContext(ctx).First(&n, "volume_id = ?", volumeID).Error
	now := time.Now().UTC()
	leaseUntil := now.Add(leaseDuration)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		status := Ready
		if !schedulable {
			status = Draining
		}
		n = Node{
			ID:         nodeID,
			Endpoint:   advertiseURL,
			VolumeID:   volumeID,
			Status:     status,
			Epoch:      rand.Text(),
			Digest:     digest("local:" + nodeID),
			Version:    version,
			Features:   features,
			LeaseUntil: &leaseUntil,
		}
		if err := c.db.WithContext(ctx).Create(&n).Error; err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	} else {
		n.Endpoint = advertiseURL
		n.Version = version
		n.Features = features
		n.LeaseUntil = &leaseUntil
		if !schedulable && n.Status == Ready {
			n.Status = Draining
		}
		if err := c.db.WithContext(ctx).Save(&n).Error; err != nil {
			return nil, err
		}
	}

	ln := &LocalNode{
		ctrl:     c,
		runner:   r,
		pool:     p,
		client:   http.Client{Timeout: 2 * time.Minute},
		nodeID:   n.ID,
		epoch:    n.Epoch,
		volumeID: volumeID,
		endpoint: advertiseURL,
		root:     root,
		boot:     rand.Text(),
		version:  version,
		features: features,
	}
	c.localNodeID = n.ID
	c.localHandler = ln.handleProbe

	ln.adoptUnassignedLocalIdentities(ctx)
	if err := ln.beatOnce(ctx); err != nil {
		return nil, err
	}
	return ln, nil
}

// adoptUnassignedLocalIdentities binds any pre-existing standalone workspaces on
// this volume to the Primary's local node so scaling out to additional Workers
// never strands historical data on a fresh empty node.
func (l *LocalNode) adoptUnassignedLocalIdentities(ctx context.Context) {
	if l.runner == nil || l.runner.State() == nil {
		return
	}
	existing, err := l.runner.State().All()
	if err != nil || len(existing) == 0 {
		return
	}
	db := l.ctrl.db.WithContext(ctx)
	for _, id := range existing {
		ns := ""
		if id.Namespace != nil {
			ns = *id.Namespace
		}
		a := Assignment{
			Subject:   id.Key,
			Namespace: ns,
			NodeID:    l.nodeID,
			Epoch:     l.epoch,
			Delivery:  rand.Text(),
			Receipt:   l.boot,
		}
		if db.Clauses(clause.OnConflict{DoNothing: true}).Create(&a).Error == nil {
			l.leases.Store(id.Key, ns)
		}
	}
}

func (l *LocalNode) NodeID() string { return l.nodeID }

// Run keeps the Primary's embedded node lease and policy assignments current.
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
				log.Warn("local primary node sync failed", "error", err)
			}
		}
	}
}

func (l *LocalNode) beatOnce(ctx context.Context) error {
	now := time.Now().UTC()
	expires := now.Add(leaseDuration)
	gateway := l.runner.Settings().Admission()
	snap := gateway.Snapshot()
	healthy := l.runner.Ready(ctx) == nil
	signing := l.ctrl.signer.Load()

	var revs []string
	_ = activeRevocations(l.ctrl.db.WithContext(ctx), now, &revs)

	var poolStats *sandbox.PoolStats
	if l.pool != nil {
		ps := l.pool.Stats()
		poolStats = &ps
	}

	var n Node
	if err := l.ctrl.db.WithContext(ctx).First(&n, "id = ?", l.nodeID).Error; err != nil {
		return err
	}
	l.epoch = n.Epoch
	if n.Status == Checking && healthy {
		n.Status = Ready
	}
	n.LeaseUntil = &expires
	n.Features = l.features
	n.Version = l.version
	if err := l.ctrl.db.WithContext(ctx).Save(&n).Error; err != nil {
		return err
	}
	l.adoptUnassignedLocalIdentities(ctx)

	// Acknowledge all pending assignments placed on the Primary's local node.
	var pending []Assignment
	if err := l.ctrl.db.WithContext(ctx).Where("node_id = ? AND epoch = ? AND receipt <> ?", l.nodeID, l.epoch, l.boot).Limit(256).Find(&pending).Error; err != nil {
		return err
	}
	for _, a := range pending {
		rules := l.ctrl.settings.RulesFor(resource.Scope{Namespace: a.Namespace, Key: a.Subject})
		gateway.Publish(resource.Scope{Namespace: a.Namespace, Key: a.Subject}, rules)
		if l.pool != nil {
			l.pool.PublishPolicy(ctx, resource.Scope{Namespace: a.Namespace, Key: a.Subject}, rules)
		}
		l.leases.Store(a.Subject, a.Namespace)
		failed := l.runner.ResourceCapabilities().Check(rules) != nil
		_ = l.ctrl.db.WithContext(ctx).Model(&Assignment{}).Where("subject = ? AND node_id = ?", a.Subject, l.nodeID).
			Updates(map[string]any{"receipt": l.boot, "policy_failed": failed}).Error
	}

	hb := liveNode{
		Heartbeat: Heartbeat{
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
			Container:   resource.Container(),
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
	_ = activeRevocations(l.ctrl.db.WithContext(ctx), now, &revs)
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

func (l *LocalNode) Authorize(ctx context.Context, raw string) (context.Context, auth.Token, error) {
	state := l.currentSnapshot(ctx)
	member := Membership{ClusterID: l.ctrl.id, NodeID: l.nodeID, Epoch: l.epoch}
	p, err := verify(raw, state, member, l.volumeID)
	if err != nil {
		return ctx, auth.Token{}, err
	}
	if state.revoked[p.Parent] {
		return ctx, auth.Token{}, sandbox.Unauthorized("inactive worker grant")
	}
	if !p.Stateless {
		if _, ok := l.leases.Load(p.Subject); !ok {
			var a Assignment
			if l.ctrl.db.WithContext(ctx).First(&a, "subject = ? AND node_id = ?", p.Subject, l.nodeID).Error != nil || a.Namespace != p.Namespace {
				return ctx, auth.Token{}, sandbox.Unauthorized("inactive worker grant")
			}
			l.leases.Store(p.Subject, p.Namespace)
		}
	}
	ctx, err = identity.WithVerified(ctx, p.Subject, p.Namespace, 0)
	if err != nil {
		return ctx, auth.Token{}, err
	}
	ctx = identity.WithRouteHints(ctx, p.Isolation, p.Stateless)
	grant := auth.Grant{Purpose: auth.Business, Permissions: p.Permissions, ExpiresAt: &p.ExpiresAt.Time}
	if p.Namespace != "" {
		grant.Namespaces = []string{p.Namespace}
	}
	return ctx, auth.Token{ID: p.Parent, Digest: p.Parent, Grant: grant}, nil
}

func (l *LocalNode) AuthorizeImport(ctx context.Context, raw string) (string, string, error) {
	state := l.currentSnapshot(ctx)
	member := Membership{ClusterID: l.ctrl.id, NodeID: l.nodeID, Epoch: l.epoch}
	p, err := verifyPurpose(raw, "workspace_import", state, member, l.volumeID)
	if err != nil {
		return "", "", err
	}
	return p.Subject, p.Namespace, nil
}

func (l *LocalNode) CheckTransfer(ctx context.Context, parent, subject, namespace string) error {
	state := l.currentSnapshot(ctx)
	if state.revoked[parent] {
		return sandbox.Unauthorized("inactive transfer grant")
	}
	var a Assignment
	if l.ctrl.db.WithContext(ctx).First(&a, "subject = ? AND node_id = ?", subject, l.nodeID).Error != nil || a.Namespace != namespace {
		return sandbox.Unauthorized("inactive transfer grant")
	}
	return nil
}

func (l *LocalNode) handleProbe(ctx context.Context, epoch string, p Probe) (Report, error) {
	if epoch != l.epoch {
		return Report{Failed: true}, nil
	}
	dummy := &Worker{runner: l.runner, pool: l.pool, client: l.client, root: l.root}
	l.leases.Range(func(k, v any) bool {
		dummy.leases.Store(k, v)
		return true
	})
	return dummy.collect(ctx, p), nil
}
