package node

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/xy200303/runbox/internal/audit"
	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/sdk/go"
)

type signingKeys struct {
	id    string
	key   ed25519.PrivateKey
	prior ed25519.PublicKey
	until time.Time
}

func (c *Controller) keyPath(pub []byte) string {
	return filepath.Join(c.state, "route-signing."+digest(string(pub))+".seed")
}

// RotateSigningKey runs only over the private controller socket. Publish the
// new seed durably before changing the database pointer. Keep only the old
// public key during the overlap so outstanding access grants remain usable.
func (c *Controller) RotateSigningKey(ctx context.Context) (string, error) {
	c.rotate.Lock()
	defer c.rotate.Unlock()
	old := c.signer.Load()
	if time.Now().Before(old.until) {
		return "", errors.New("previous signing key still active")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	path := c.keyPath(pub)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	_, err = f.Write(priv.Seed())
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return "", err
	}
	dir, err := os.Open(c.state)
	if err != nil {
		return "", err
	}
	if err = errors.Join(dir.Sync(), dir.Close()); err != nil {
		return "", err
	}
	next := &signingKeys{id: digest(string(pub)), key: priv, prior: old.key.Public().(ed25519.PublicKey), until: time.Now().UTC().Add(accessLifetime + time.Minute)}
	err = c.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cl Cluster
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&cl, "slot = ?", 1).Error; err != nil {
			return err
		}
		if cl.ID != c.id || !bytes.Equal(cl.PublicKey, next.prior) {
			return errors.New("cluster signing key changed")
		}
		cl.PriorKey, cl.PriorUntil, cl.PublicKey = next.prior, next.until, pub
		if c.seal != nil {
			cl.SealedSeed = c.seal.Seal(nil, nil, priv.Seed(), []byte(cl.ID+"/seed"))
		}
		if err := tx.Save(&cl).Error; err != nil {
			return err
		}
		return audit.Record(tx, audit.Event{Actor: "local", Action: "cluster.signing.rotate", Target: next.id, Replacement: old.id})
	})
	// On an ambiguous commit keep both files. The database selects the
	// authoritative one on startup.
	if err != nil {
		return "", err
	}
	c.signer.Store(next)
	c.NotifyWorkers()
	if err := os.Remove(c.keyPath(next.prior)); err != nil && !os.IsNotExist(err) {
		return next.id, errors.New("signing key rotated but prior seed could not be removed")
	}
	return next.id, nil
}

func activeRevocations(db *gorm.DB, now time.Time, ids *[]string) error {
	return db.Model(&auth.Token{}).Where("purpose = ? AND revoked_at > ?", auth.Business, now.Add(-accessLifetime-time.Minute)).Order("id").Pluck("id", ids).Error
}

func revocationDigest(ids []string) string { return digest(strings.Join(ids, "\n")) }

// Acknowledge only an exact snapshot match. Offline workers and newer
// revocation batches count as unconfirmed until the next receipt.
func (c *Controller) Revocations(ctx context.Context, tokens []auth.Token) error {
	now := time.Now().UTC()
	var recent []*sandbox.RevocationStatus
	for i := range tokens {
		t := &tokens[i]
		if t.Purpose != auth.Business || t.RevokedAt == nil {
			continue
		}
		expires := t.RevokedAt.Add(accessLifetime)
		if t.ExpiresAt != nil && t.ExpiresAt.Before(expires) {
			expires = *t.ExpiresAt
		}
		t.Revocation = &sandbox.RevocationStatus{AccessUntil: expires}
		if expires.After(now) {
			recent = append(recent, t.Revocation)
		}
	}
	if len(recent) == 0 {
		return nil
	}
	db := c.db.WithContext(ctx)
	var ids []string
	if err := activeRevocations(db, now, &ids); err != nil {
		return err
	}
	hash := revocationDigest(ids)
	var nodes []Node
	if err := db.Select("id", "epoch").Where("status IN ? AND lease_until > ?", []string{Ready, Checking, Draining}, now.Add(-5*time.Second)).Find(&nodes).Error; err != nil {
		return err
	}
	confirmed := 0
	for _, n := range nodes {
		h, err := c.live(ctx, n.ID)
		if err == nil && h != nil && h.Epoch == n.Epoch && h.Revocations == hash {
			confirmed++
		}
	}
	for _, r := range recent {
		r.Workers = len(nodes)
		r.Confirmed = confirmed
	}
	return nil
}
