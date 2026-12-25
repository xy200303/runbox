package node

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/xy200303/runbox/internal/audit"
	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/sdk/go"
)

// Relocate keeps the logical node and volume together. Only the operator
// can confirm that the old host no longer has access to the storage.
func (c *Controller) Relocate(ctx context.Context, id string, req sandbox.Relocation, actor, request string) (sandbox.RestoreGrant, error) {
	var grant sandbox.RestoreGrant
	endpoint, err := config.EndpointWithScheme(req.Endpoint, c.allowHTTP)
	if err != nil || endpoint == c.url || !req.SourceFenced || req.VolumeID == "" {
		return grant, sandbox.BadRequest("confirm source fencing, original volume ID and destination HTTPS origin")
	}
	err = c.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var n Node
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&n, "id = ?", id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return sandbox.NotFound("node not found")
			}
			return err
		}
		now := time.Now().UTC()
		if n.Status != Draining || n.VolumeID != req.VolumeID {
			return sandbox.Conflict("node_state", "drain the node and verify the volume ID")
		}
		if n.LeaseUntil != nil && now.Before(n.LeaseUntil.Add(5*time.Second)) {
			return sandbox.Conflict("active_leases", "stop the source and wait five seconds past lease expiry")
		}
		var count int64
		if err := tx.Model(&Node{}).Where("endpoint = ? AND id <> ?", endpoint, id).Count(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			return sandbox.Conflict("already_registered", "destination endpoint already registered")
		}
		grant = sandbox.RestoreGrant{RestoreToken: "rbr_" + rand.Text() + rand.Text(), ExpiresAt: now.Add(15 * time.Minute)}
		n.Endpoint, n.Epoch, n.Digest, n.LeaseUntil = endpoint, rand.Text(), "", nil
		n.RestoreDigest, n.RestoreUntil = digest(grant.RestoreToken), &grant.ExpiresAt
		n.Features, n.Version = nil, ""
		if err := tx.Save(&n).Error; err != nil {
			return err
		}
		// Invalidate all old lease receipts atomically with the node token.
		if err := tx.Model(&Assignment{}).Where("node_id = ?", id).Updates(map[string]any{
			"epoch": n.Epoch, "receipt": "", "policy_failed": false,
		}).Error; err != nil {
			return err
		}
		return audit.Record(tx, audit.Event{Actor: actor, RequestID: request, Action: "node.relocate", Target: id, Changes: "volume=" + n.VolumeID + " endpoint=" + endpoint})
	})
	if err != nil {
		return sandbox.RestoreGrant{}, err
	}
	return grant, nil
}

// The one-time recovery credential is scoped to an existing binding. It is
// independent of the cluster-wide joining policy and never grants data access.
func (c *Controller) recoverVolume(ctx context.Context, raw string, req Registration, endpoint string) (Membership, error) {
	var member Membership
	invalid := sandbox.Unauthorized("invalid or expired volume recovery grant")
	err := c.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var n Node
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&n, "volume_id = ?", req.VolumeID).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return invalid
		}
		if err != nil {
			return err
		}
		if n.Status != Draining || n.Digest != "" || n.Endpoint != endpoint || n.RestoreUntil == nil || !time.Now().Before(*n.RestoreUntil) || raw == "" || subtle.ConstantTimeCompare([]byte(digest(raw)), []byte(n.RestoreDigest)) != 1 {
			return invalid
		}
		member = Membership{ClusterID: c.id, NodeID: n.ID, Epoch: n.Epoch, NodeToken: "rbn_" + rand.Text() + rand.Text()}
		n.Digest, n.RestoreDigest, n.RestoreUntil = digest(member.NodeToken), "", nil
		n.Features, n.Version = req.Features, req.Version
		if err := tx.Save(&n).Error; err != nil {
			return err
		}
		return audit.Record(tx, audit.Event{Actor: n.ID, Action: "node.restore", Target: n.VolumeID})
	})
	if err != nil {
		return Membership{}, err
	}
	return member, nil
}
