package node

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/xy200303/runbox/internal/audit"
	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/infrastructure/cache"
	"github.com/xy200303/runbox/internal/settings"
	"github.com/xy200303/runbox/sdk/go"
)

type Controller struct {
	db           *gorm.DB
	cache        cache.Cache
	settings     *settings.Service
	id, url      string
	allowHTTP    bool
	localNodeID  string
	localHandler func(context.Context, string, Probe) (Report, error)
	seal         cipher.AEAD
	signer       atomic.Pointer[signingKeys]
	rotate       sync.Mutex
	state        string
	signals      sync.Map
	monitor      monitorRequests
}

func notReady() error {
	return sandbox.NewError(503, "cluster_unavailable", "cluster state unavailable")
}
func noKey() error {
	return sandbox.NewError(503, "join_key_unavailable", "join encryption key unavailable")
}

func OpenController(db *gorm.DB, ephemeral cache.Cache, policy *settings.Service, opts config.Cluster, state string) (*Controller, error) {
	c := &Controller{db: db, cache: ephemeral, settings: policy, url: opts.ControllerURL, allowHTTP: opts.AllowHTTPCluster}
	joinKey := opts.JoinKey
	if joinKey == "" && opts.Role == config.Primary {
		autoPath := filepath.Join(state, "cluster-join.key")
		if raw, err := os.ReadFile(autoPath); err == nil {
			joinKey = string(raw)
		} else if os.IsNotExist(err) {
			var rnd [32]byte
			if _, e := rand.Read(rnd[:]); e != nil {
				return nil, e
			}
			joinKey = hex.EncodeToString(rnd[:])
			if e := os.WriteFile(autoPath, []byte(joinKey), 0600); e != nil {
				return nil, e
			}
		}
	}
	if joinKey != "" {
		key, err := hex.DecodeString(joinKey)
		if err != nil || len(key) != 32 {
			return nil, noKey()
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, noKey()
		}
		c.seal, err = cipher.NewGCMWithRandomNonce(block)
		if err != nil {
			return nil, noKey()
		}
	}
	if err := db.AutoMigrate(&Cluster{}, &Node{}, &Assignment{}); err != nil {
		return nil, errors.New("cluster schema migration failed")
	}
	c.state = state
	var cluster Cluster
	err := db.Where("slot = ?", 1).First(&cluster).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if c.seal == nil {
			return nil, fmt.Errorf("RUNBOX_JOIN_KEY required to initialize a cluster")
		}
		var n int64
		for _, table := range []any{&Node{}, &Assignment{}} {
			if db.Model(table).Count(&n).Error != nil || n != 0 {
				return nil, errors.New("incomplete cluster metadata")
			}
		}
		pub, priv, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return nil, e
		}
		cluster = Cluster{Slot: 1, ID: "cluster_" + rand.Text(), Approval: "manual", Enabled: true, PublicKey: pub}
		if opts.Role == config.Primary {
			cluster.Approval = "auto"
		}
		c.setJoin(&cluster, opts.JoinToken)
		cluster.SealedSeed = c.seal.Seal(nil, nil, priv.Seed(), []byte(cluster.ID+"/seed"))
		f, e := os.OpenFile(c.keyPath(pub), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return nil, errors.New("cannot initialize signing key, verify controller state volume")
		}
		_, e = f.Write(priv.Seed())
		if e == nil {
			e = f.Sync()
		}
		e = errors.Join(e, f.Close())
		if e != nil {
			return nil, errors.New("cannot persist signing key")
		}
		if e = db.Transaction(func(tx *gorm.DB) error {
			if e := tx.Create(&cluster).Error; e != nil {
				return e
			}
			return audit.Record(tx, audit.Event{Actor: "local", Action: "cluster.initialize", Target: cluster.ID})
		}); e != nil {
			return nil, errors.New("cluster initialization failed, verify database and signing key before retrying")
		}
	} else if err != nil {
		return nil, notReady()
	}
	seed, err := os.ReadFile(c.keyPath(cluster.PublicKey))
	if err != nil && c.seal != nil && len(cluster.SealedSeed) > 0 {
		if unsealed, openErr := c.seal.Open(nil, nil, cluster.SealedSeed, []byte(cluster.ID+"/seed")); openErr == nil && len(unsealed) == ed25519.SeedSize {
			seed, err = unsealed, nil
		}
	}
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("controller signing key unavailable")
	}
	key := ed25519.NewKeyFromSeed(seed)
	if !ed25519.PublicKey(cluster.PublicKey).Equal(key.Public()) {
		return nil, errors.New("controller state volume belongs to a different cluster")
	}
	c.signer.Store(&signingKeys{key: key, id: digest(string(cluster.PublicKey)), prior: cluster.PriorKey, until: cluster.PriorUntil})
	c.id = cluster.ID
	if _, err := c.unseal(cluster); err != nil {
		c.seal = nil
	}
	return c, nil
}

func (c *Controller) setJoin(cl *Cluster, raw string) {
	if raw == "" {
		raw = "rbj_" + rand.Text() + rand.Text()
	}
	cl.TokenID = "join_" + rand.Text()
	cl.Digest = digest(raw)
	cl.Sealed = c.seal.Seal(nil, nil, []byte(raw), []byte(cl.ID+"/"+cl.TokenID))
}
func (c *Controller) unseal(cl Cluster) (string, error) {
	if c.seal == nil {
		return "", noKey()
	}
	raw, err := c.seal.Open(nil, nil, cl.Sealed, []byte(cl.ID+"/"+cl.TokenID))
	if err != nil || subtle.ConstantTimeCompare([]byte(digest(string(raw))), []byte(cl.Digest)) != 1 {
		return "", noKey()
	}
	return string(raw), nil
}

func (c *Controller) config(cl Cluster) sandbox.JoinConfig {
	return sandbox.JoinConfig{ControllerURL: c.url, TokenID: cl.TokenID, Approval: cl.Approval, Enabled: cl.Enabled, CanReveal: c.seal != nil}
}

func (c *Controller) JoinConfig(ctx context.Context) (sandbox.JoinConfig, error) {
	var cl Cluster
	if c.db.WithContext(ctx).First(&cl, "slot = ?", 1).Error != nil {
		return sandbox.JoinConfig{}, notReady()
	}
	return c.config(cl), nil
}

func (c *Controller) ChangeJoin(ctx context.Context, actor, request, action string, patch sandbox.JoinUpdate) (any, error) {
	var result any
	err := c.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cl Cluster
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&cl, "slot = ?", 1).Error; err != nil {
			return err
		}
		e := audit.Event{Actor: actor, RequestID: request, Action: "join." + action, Target: cl.TokenID}
		switch action {
		case "reveal":
			raw, err := c.unseal(cl)
			if err != nil {
				return err
			}
			result = sandbox.JoinSecret{TokenID: cl.TokenID, Token: raw}
			return audit.Record(tx, e)
		case "rotate":
			if c.seal == nil {
				return noKey()
			}
			c.setJoin(&cl, "")
			e.Replacement = cl.TokenID
		case "configure":
			if patch.Enabled == nil && patch.Approval == nil {
				return sandbox.BadRequest("empty join configuration")
			}
			if patch.Enabled != nil {
				cl.Enabled = *patch.Enabled
			}
			if patch.Approval != nil {
				if *patch.Approval != "auto" && *patch.Approval != "manual" {
					return sandbox.BadRequest("expected manual or auto approval")
				}
				cl.Approval = *patch.Approval
			}
			e.Changes = fmt.Sprintf("enabled=%t approval=%s", cl.Enabled, cl.Approval)
		default:
			return sandbox.BadRequest("invalid join action")
		}
		if err := tx.Save(&cl).Error; err != nil {
			return err
		}
		result = c.config(cl)
		return audit.Record(tx, e)
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (c *Controller) Join(ctx context.Context, token string, req Registration) (Membership, error) {
	var out Membership
	endpoint, err := config.EndpointWithScheme(req.Endpoint, c.allowHTTP)
	vol, e := hex.DecodeString(req.VolumeID)
	if err != nil || (endpoint == c.url && c.localNodeID == "") || e != nil || len(vol) != 16 || hex.EncodeToString(vol) != req.VolumeID || req.Version == "" || len(req.Version) > 64 || len(req.Features) > 256 {
		return out, sandbox.BadRequest("invalid worker endpoint, volume, version or features")
	}
	if req.Restore {
		return c.recoverVolume(ctx, token, req, endpoint)
	}
	err = c.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cl Cluster
		// New nodes share the registration gate. A policy update or rotation takes
		// the exclusive side of the same row lock and never locks any data request.
		if e := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&cl, "slot = ?", 1).Error; e != nil {
			return e
		}
		if token == "" || subtle.ConstantTimeCompare([]byte(digest(token)), []byte(cl.Digest)) != 1 {
			return sandbox.Unauthorized("invalid join token")
		}
		if !cl.Enabled {
			return sandbox.Forbidden("registration paused")
		}
		out = Membership{ClusterID: c.id, NodeID: "node_" + rand.Text(), NodeToken: "rbn_" + rand.Text() + rand.Text(), Epoch: rand.Text()}
		n := Node{ID: out.NodeID, Endpoint: endpoint, VolumeID: req.VolumeID, Status: Pending, Epoch: out.Epoch, Digest: digest(out.NodeToken), Version: req.Version, Features: req.Features}
		if cl.Approval == "auto" {
			n.Status = Checking
		}
		insert := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&n)
		if insert.Error != nil {
			return insert.Error
		}
		if insert.RowsAffected != 1 {
			return sandbox.Conflict("already_registered", "worker volume or endpoint already registered")
		}
		return audit.Record(tx, audit.Event{Actor: cl.TokenID, Action: "node.join", Target: n.ID})
	})
	if err != nil {
		return Membership{}, err
	}
	return out, nil
}
