package node

import (
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/xy200303/runbox/internal/audit"
	"github.com/xy200303/runbox/internal/infrastructure/cache"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/sdk/go"
)

func (c *Controller) signal(id string) chan struct{} {
	v, _ := c.signals.LoadOrStore(id, make(chan struct{}, 1))
	return v.(chan struct{})
}
func (c *Controller) wake(id string) {
	select {
	case c.signal(id) <- struct{}{}:
	default:
	}
}

// NotifyWorkers wakes current heartbeat polls after a policy change or revocation.
// A worker between requests will read the same durable state on its next poll.
func (c *Controller) NotifyWorkers() {
	c.signals.Range(func(key, _ any) bool {
		c.wake(key.(string))
		return true
	})
}

func (c *Controller) ChangeNode(ctx context.Context, id, action, actor, request string) error {
	err := c.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var n Node
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&n, "id = ?", id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return sandbox.NotFound("node not found")
			}
			return err
		}
		switch action {
		case "approve":
			if n.Status != Pending {
				return sandbox.Conflict("node_state", "node is not pending")
			}
			n.Status = Checking
		case "drain":
			if n.Status != Ready && n.Status != Checking && n.Status != Draining {
				return sandbox.Conflict("node_state", "cannot drain this node")
			}
			n.Status = Draining
		case "resume":
			if n.Status != Draining || n.Digest == "" || n.LeaseUntil == nil || !n.LeaseUntil.After(time.Now()) {
				return sandbox.Conflict("node_state", "expected an active draining worker")
			}
			h, err := c.live(ctx, id)
			if err != nil {
				return err
			}
			if h == nil || h.Epoch != n.Epoch || !h.Healthy || h.Gateway.Limits != c.settings.Admission().Snapshot().Limits {
				return sandbox.Conflict("node_not_ready", "wait for a healthy heartbeat and current settings")
			}
			var pending int64
			if err := tx.Model(&Assignment{}).Where("node_id = ? AND (receipt <> ? OR policy_failed)", id, h.Boot).Count(&pending).Error; err != nil {
				return err
			}
			if pending != 0 {
				return sandbox.Conflict("policy_pending", "waiting for worker policy acknowledgements")
			}
			n.Status = Ready
		case "remove":
			if n.Status != Pending && n.Status != Draining {
				return sandbox.Conflict("node_state", "drain node before removal")
			}
			var count int64
			if err := tx.Model(&Assignment{}).Where("node_id = ?", id).Count(&count).Error; err != nil {
				return err
			}
			if count != 0 || n.LeaseUntil != nil && n.LeaseUntil.After(time.Now()) {
				return sandbox.Conflict("active_leases", "node still has workspace assignments or an active lease")
			}
			n.Status = Revoked
			n.Digest, n.RestoreDigest, n.RestoreUntil = "", "", nil
			n.Endpoint = "revoked:" + n.ID
		default:
			return sandbox.BadRequest("invalid node action")
		}
		if err := tx.Save(&n).Error; err != nil {
			return err
		}
		return audit.Record(tx, audit.Event{Actor: actor, RequestID: request, Action: "node." + action, Target: id})
	})
	if err == nil {
		c.wake(id)
	}
	return err
}

func (c *Controller) live(ctx context.Context, id string) (*liveNode, error) {
	data, err := c.cache.Get(ctx, "heartbeat:"+id)
	if errors.Is(err, cache.ErrMiss) {
		return nil, nil
	}
	if err != nil {
		return nil, notReady()
	}
	var h liveNode
	if json.Unmarshal([]byte(data), &h) != nil || time.Since(h.Last) >= heartbeatTTL {
		return nil, nil
	}
	return &h, nil
}

func (c *Controller) Nodes(ctx context.Context) ([]sandbox.NodeStatus, error) {
	var nodes []Node
	db := c.db.WithContext(ctx)
	if err := db.Where("status <> ?", Revoked).Order("created_at").Find(&nodes).Error; err != nil {
		return nil, err
	}
	type total struct {
		NodeID, Receipt string
		Total, Failed   int64
	}
	var totals []total
	if err := db.Model(&Assignment{}).Select("node_id, receipt, COUNT(*) AS total, COUNT(CASE WHEN policy_failed THEN 1 END) AS failed").Group("node_id, receipt").Scan(&totals).Error; err != nil {
		return nil, err
	}
	counts := make(map[string][]total, len(nodes))
	for _, row := range totals {
		counts[row.NodeID] = append(counts[row.NodeID], row)
	}
	out := make([]sandbox.NodeStatus, 0, len(nodes))
	for _, n := range nodes {
		row := sandbox.NodeStatus{LeaseUntil: n.LeaseUntil, RestoreUntil: n.RestoreUntil, ID: n.ID, Status: n.Status, Endpoint: n.Endpoint, VolumeID: n.VolumeID, Version: n.Version, Features: n.Features, RegisteredAt: n.CreatedAt}
		h, err := c.live(ctx, n.ID)
		if err != nil {
			return nil, err
		}
		if h != nil && h.Epoch == n.Epoch {
			row.LastHeartbeat = &h.Last
			stats := h.Gateway.Counters()
			row.Gateway = &stats
			row.Running = h.Gateway.Running
			row.Queued = h.Gateway.Queued
			row.Volume = &h.Volume
			row.Container = h.Container
			row.Pool = h.Pool
			row.Applied = (*sandbox.AdmissionLimits)(&h.Gateway.Limits)
		} else if n.Status == Ready {
			row.Status = "offline"
		}
		row.Local = c.localNodeID != "" && n.ID == c.localNodeID
		row.Schedulable = row.Status == Ready
		// A restarted worker applies leases in batches. Acknowledgements from
		// a previous process do not confirm the new process's policy.
		for _, group := range counts[n.ID] {
			row.Assignments += group.Total
			if group.Receipt == "" || h != nil && h.Epoch == n.Epoch && h.Boot != group.Receipt {
				row.PolicyPending += group.Total
			} else {
				row.PolicyFailed += group.Failed
			}
		}
		out = append(out, row)
	}
	return out, nil
}

// A heartbeat is an outbound worker request. It doubles as a short long poll
// for placement updates so workers need no inbound management port.
func (c *Controller) Heartbeat(ctx context.Context, id, raw string, h Heartbeat) (Policy, error) {
	var policy Policy
	if len(h.KeyID) > 64 || len(h.Revocations) > 64 || h.ClusterID != c.id || h.Boot == "" || len(h.Boot) > 64 || len(h.Received) > 128 || len(h.Features) > 256 || len(h.Version) > 64 {
		return policy, sandbox.BadRequest("invalid heartbeat")
	}
	for _, ack := range h.Received {
		if !sandbox.ValidKey(ack.Subject) || ack.Delivery == "" || len(ack.Delivery) > 64 {
			return policy, sandbox.BadRequest("invalid lease acknowledgement")
		}
	}
	now := time.Now().UTC()
	expires := now.Add(leaseDuration)
	var n Node
	limits := c.settings.Admission().Snapshot().Limits
	var established bool
	err := c.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&n, "id = ?", id).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err != nil || n.Status == Revoked || raw == "" || subtle.ConstantTimeCompare([]byte(digest(raw)), []byte(n.Digest)) != 1 {
			return sandbox.Unauthorized("invalid node token")
		}
		if h.VolumeID != n.VolumeID || h.Endpoint != n.Endpoint || h.Epoch != n.Epoch {
			return sandbox.Conflict("node_mismatch", "node binding mismatch")
		}
		if n.Status == Pending {
			return nil
		}
		established = n.Status == Ready || n.Status == Draining
		if n.Status != Draining {
			n.Status = Checking
			// A live policy update must not take an otherwise healthy node offline.
			if h.Healthy && (established || h.Gateway.Limits == limits) {
				n.Status = Ready
			}
		}
		n.LeaseUntil = &expires
		n.Features = h.Features
		n.Version = h.Version
		if err := tx.Save(&n).Error; err != nil {
			return err
		}
		if len(h.Received) > 0 {
			return recordReceipts(tx, n, h)
		}
		return nil
	})
	if err != nil {
		return policy, err
	}
	policy.Status = n.Status
	if n.Status == Pending {
		return policy, nil
	}
	h.Received = nil
	data, err := json.Marshal(liveNode{Heartbeat: h, Last: now})
	if err != nil || c.cache.Put(ctx, "heartbeat:"+id, string(data), heartbeatTTL) != nil {
		return Policy{}, notReady()
	}
	policy.Expires = expires
	db := c.db.WithContext(ctx)
	outstanding := func() error {
		return db.Where("node_id = ? AND epoch = ? AND receipt <> ?", id, n.Epoch, h.Boot).Order("created_at").Limit(128).Find(&policy.Leases).Error
	}
	if err := outstanding(); err != nil {
		return Policy{}, err
	}
	if established && h.Healthy && h.Gateway.Limits == limits && n.Status != Checking && len(policy.Leases) == 0 {
		select {
		case <-ctx.Done():
			return Policy{}, ctx.Err()
		case <-c.signal(id):
			if err := outstanding(); err != nil {
				return Policy{}, err
			}
		case <-time.After(4 * time.Second):
		}
	}
	for i := range policy.Leases {
		a := &policy.Leases[i]
		a.Rules = c.settings.RulesFor(resource.Scope{Namespace: a.Namespace, Key: a.Subject})
	}
	signing := c.signer.Load()
	policy.PublicKey = signing.key.Public().(ed25519.PublicKey)
	if time.Now().Before(signing.until) {
		policy.PriorKey, policy.PriorUntil = signing.prior, signing.until
	}
	policy.Limits = c.settings.Admission().Snapshot().Limits
	if err := activeRevocations(db, now, &policy.Revoked); err != nil {
		return Policy{}, err
	}
	policy.Probes = c.monitor.dispatch(n, h.Boot)
	if len(policy.Probes) == probeBatch {
		c.wake(id)
	}
	return policy, nil
}
