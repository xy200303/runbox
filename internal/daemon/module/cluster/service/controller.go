package service

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/cache"
	assetscontract "github.com/xy200303/runbox/internal/daemon/module/assets/contract"
	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	"github.com/xy200303/runbox/internal/daemon/module/cluster/contract"
	"github.com/xy200303/runbox/internal/daemon/module/cluster/dto"
	policycontract "github.com/xy200303/runbox/internal/daemon/module/policy/contract"
	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/config"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type signingKeys struct {
	id    string
	key   ed25519.PrivateKey
	prior ed25519.PublicKey
	until time.Time
}

type liveNode struct {
	dto.Heartbeat
	Last time.Time
}

type Controller struct {
	assets       assetscontract.Source
	store        Store
	tokens       authcontract.Authenticator
	cache        cache.Cache
	policy       policycontract.Gateway
	id, url      string
	allowHTTP    bool
	localNodeID  string
	localHandler func(context.Context, string, dto.Probe) (dto.Report, error)
	seal         cipher.AEAD
	signer       atomic.Pointer[signingKeys]
	rotate       sync.Mutex
	state        string
	signals      sync.Map
	monitor      monitorRequests
}

var _ contract.ControlPlane = (*Controller)(nil)

func notReady() error {
	return sandbox.NewError(503, "cluster_unavailable", "cluster state unavailable")
}

func noKey() error {
	return sandbox.NewError(503, "join_key_unavailable", "join encryption key unavailable")
}

func OpenController(
	store Store,
	tokens authcontract.Authenticator,
	ephemeral cache.Cache,
	policy policycontract.Gateway,
	opts config.Cluster,
	state string,
) (*Controller, error) {
	c := &Controller{
		store:     store,
		tokens:    tokens,
		cache:     ephemeral,
		policy:    policy,
		url:       opts.ControllerURL,
		allowHTTP: opts.AllowHTTPCluster,
		state:     state,
	}
	if err := os.MkdirAll(state, 0700); err != nil {
		return nil, err
	}
	autoPath := filepath.Join(state, "cluster-join.key")
	var joinKey string
	if raw, err := os.ReadFile(autoPath); err == nil {
		joinKey = strings.TrimSpace(string(raw))
	} else if os.IsNotExist(err) {
		var rnd [32]byte
		if _, e := rand.Read(rnd[:]); e != nil {
			return nil, e
		}
		joinKey = hex.EncodeToString(rnd[:])
		if e := os.WriteFile(autoPath, []byte(joinKey), 0600); e != nil {
			return nil, e
		}
	} else {
		return nil, err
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

	cluster, err := store.LoadOrInitCluster(context.Background(), func() (ClusterMeta, error) {
		if c.seal == nil {
			return ClusterMeta{}, noKey()
		}
		pub, priv, e := ed25519.GenerateKey(rand.Reader)
		if e != nil {
			return ClusterMeta{}, e
		}
		cl := ClusterMeta{Slot: 1, ID: "cluster_" + rand.Text(), Approval: "auto", Enabled: true, PublicKey: pub}
		c.setJoin(&cl, opts.JoinToken)
		cl.SealedSeed = c.seal.Seal(nil, nil, priv.Seed(), []byte(cl.ID+"/seed"))
		f, e := os.OpenFile(c.keyPath(pub), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return ClusterMeta{}, errors.New("cannot initialize signing key, verify controller state volume")
		}
		_, e = f.Write(priv.Seed())
		if e == nil {
			e = f.Sync()
		}
		if errors.Join(e, f.Close()) != nil {
			return ClusterMeta{}, errors.New("cannot persist signing key")
		}
		return cl, nil
	})
	if err != nil {
		return nil, err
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
	c.signer.Store(&signingKeys{
		key:   key,
		id:    digest(string(cluster.PublicKey)),
		prior: cluster.PriorKey,
		until: cluster.PriorUntil,
	})
	c.id = cluster.ID
	if _, err := c.unseal(cluster); err != nil {
		c.seal = nil
	}
	return c, nil
}

func (c *Controller) keyPath(pub []byte) string {
	return filepath.Join(c.state, "route-signing."+digest(string(pub))+".seed")
}

func (c *Controller) setJoin(cl *ClusterMeta, raw string) {
	if raw == "" {
		raw = "rbj_" + rand.Text() + rand.Text()
	}
	cl.TokenID = "join_" + rand.Text()
	cl.Digest = digest(raw)
	cl.Sealed = c.seal.Seal(nil, nil, []byte(raw), []byte(cl.ID+"/"+cl.TokenID))
}

func (c *Controller) unseal(cl ClusterMeta) (string, error) {
	if c.seal == nil {
		return "", noKey()
	}
	raw, err := c.seal.Open(nil, nil, cl.Sealed, []byte(cl.ID+"/"+cl.TokenID))
	if err != nil || subtle.ConstantTimeCompare([]byte(digest(string(raw))), []byte(cl.Digest)) != 1 {
		return "", noKey()
	}
	return string(raw), nil
}

func (c *Controller) joinView(cl ClusterMeta) sandbox.JoinConfig {
	return sandbox.JoinConfig{
		ControllerURL: c.url,
		TokenID:       cl.TokenID,
		Approval:      cl.Approval,
		Enabled:       cl.Enabled,
		CanReveal:     c.seal != nil,
	}
}

func (c *Controller) JoinConfig(ctx context.Context) (sandbox.JoinConfig, error) {
	cl, err := c.store.GetCluster(ctx)
	if err != nil {
		return sandbox.JoinConfig{}, err
	}
	return c.joinView(cl), nil
}

func (c *Controller) NodesSnapshot(ctx context.Context) ([]sandbox.NodeStatus, sandbox.JoinConfig, error) {
	nodes, err := c.Nodes(ctx)
	if err != nil {
		return nil, sandbox.JoinConfig{}, err
	}
	join, err := c.JoinConfig(ctx)
	if err != nil {
		return nil, sandbox.JoinConfig{}, err
	}
	return nodes, join, nil
}

func (c *Controller) ChangeJoin(ctx context.Context, actor, requestID, action string, patch sandbox.JoinUpdate) (any, error) {
	return c.store.UpdateJoin(ctx, actor, requestID, action, func(cl *ClusterMeta) (any, string, string, error) {
		switch action {
		case "reveal":
			raw, err := c.unseal(*cl)
			if err != nil {
				return nil, "", "", err
			}
			return sandbox.JoinSecret{TokenID: cl.TokenID, Token: raw}, "", "", nil
		case "rotate":
			if c.seal == nil {
				return nil, "", "", noKey()
			}
			c.setJoin(cl, "")
			return c.joinView(*cl), cl.TokenID, "", nil
		case "configure":
			if patch.Enabled == nil && patch.Approval == nil {
				return nil, "", "", sandbox.BadRequest("empty join configuration")
			}
			if patch.Enabled != nil {
				cl.Enabled = *patch.Enabled
			}
			if patch.Approval != nil {
				if *patch.Approval != "auto" && *patch.Approval != "manual" {
					return nil, "", "", sandbox.BadRequest("expected manual or auto approval")
				}
				cl.Approval = *patch.Approval
			}
			return c.joinView(*cl), "", fmt.Sprintf("enabled=%t approval=%s", cl.Enabled, cl.Approval), nil
		default:
			return nil, "", "", sandbox.BadRequest("invalid join action")
		}
	})
}

func (c *Controller) Join(ctx context.Context, token string, req dto.Registration) (dto.Membership, error) {
	var out dto.Membership
	endpoint, err := config.EndpointWithScheme(req.Endpoint, c.allowHTTP)
	vol, e := hex.DecodeString(req.VolumeID)
	if err != nil || (endpoint == c.url && c.localNodeID == "") || e != nil || len(vol) != 16 || hex.EncodeToString(vol) != req.VolumeID || req.Version == "" || len(req.Version) > 64 || len(req.Features) > 256 {
		return out, sandbox.BadRequest("invalid worker endpoint, volume, version or features")
	}
	var tokDigest string
	if token != "" {
		tokDigest = digest(token)
	}
	err = c.store.RegisterNode(ctx, tokDigest, func(cl ClusterMeta) (NodeMeta, error) {
		out = dto.Membership{
			ClusterID: c.id,
			NodeID:    "node_" + rand.Text(),
			NodeToken: "rbn_" + rand.Text() + rand.Text(),
			Epoch:     rand.Text(),
		}
		status := Pending
		if cl.Approval == "auto" {
			status = Checking
		}
		return NodeMeta{
			ID:       out.NodeID,
			Endpoint: endpoint,
			VolumeID: req.VolumeID,
			Status:   status,
			Epoch:    out.Epoch,
			Digest:   digest(out.NodeToken),
			Version:  req.Version,
			Features: req.Features,
		}, nil
	})
	if err != nil {
		return dto.Membership{}, err
	}
	return out, nil
}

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

func (c *Controller) NotifyWorkers() {
	c.signals.Range(func(key, _ any) bool {
		c.wake(key.(string))
		return true
	})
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

func (c *Controller) ChangeNode(ctx context.Context, id, action, actor, requestID string) error {
	err := c.store.ChangeNode(ctx, id, actor, requestID, action, func(n NodeMeta) error {
		h, err := c.live(ctx, id)
		if err != nil {
			return err
		}
		if h == nil || h.Epoch != n.Epoch || !h.Healthy || h.Gateway.Limits != c.policy.Admission().Snapshot().Limits {
			return sandbox.Conflict("node_not_ready", "wait for a healthy heartbeat and current settings")
		}
		pending, err := c.store.PendingReceiptCount(ctx, id, h.Boot)
		if err != nil {
			return err
		}
		if pending != 0 {
			return sandbox.Conflict("policy_pending", "waiting for worker policy acknowledgements")
		}
		return nil
	})
	if err == nil {
		c.wake(id)
	}
	return err
}

func (c *Controller) Nodes(ctx context.Context) ([]sandbox.NodeStatus, error) {
	nodes, totals, err := c.store.ListActiveNodes(ctx)
	if err != nil {
		return nil, err
	}
	counts := make(map[string][]AssignmentTotal, len(nodes))
	for _, row := range totals {
		counts[row.NodeID] = append(counts[row.NodeID], row)
	}
	out := make([]sandbox.NodeStatus, 0, len(nodes))
	for _, n := range nodes {
		row := sandbox.NodeStatus{
			LeaseUntil:   n.LeaseUntil,
			ID:           n.ID,
			Status:       n.Status,
			Endpoint:     n.Endpoint,
			VolumeID:     n.VolumeID,
			Version:      n.Version,
			Features:     n.Features,
			RegisteredAt: n.CreatedAt,
		}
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
		for _, group := range counts[n.ID] {
			row.Assignments += group.Total
			if group.Receipt == "" || (h != nil && h.Epoch == n.Epoch && h.Boot != group.Receipt) {
				row.PolicyPending += group.Total
			} else {
				row.PolicyFailed += group.Failed
			}
		}
		out = append(out, row)
	}
	return out, nil
}

func (c *Controller) Heartbeat(ctx context.Context, id, raw string, h dto.Heartbeat) (dto.Policy, error) {
	var out dto.Policy
	if len(h.KeyID) > 64 || len(h.Revocations) > 64 || h.ClusterID != c.id || h.Boot == "" || len(h.Boot) > 64 || len(h.Received) > 128 || len(h.Features) > 256 || len(h.Version) > 64 {
		return out, sandbox.BadRequest("invalid heartbeat")
	}
	acks := make([]ReceiptAck, 0, len(h.Received))
	for _, ack := range h.Received {
		if (ack.Group != "" && !sandbox.ValidNamespace(ack.Group)) || !sandbox.ValidKey(ack.Subject) || ack.Delivery == "" || len(ack.Delivery) > 64 {
			return out, sandbox.BadRequest("invalid lease acknowledgement")
		}
		acks = append(acks, ReceiptAck{Group: ack.Group, Subject: ack.Subject, Delivery: ack.Delivery, Failed: ack.Failed})
	}
	now := time.Now().UTC()
	expires := now.Add(leaseDuration)
	limits := c.policy.Admission().Snapshot().Limits
	var rawDigest string
	if raw != "" {
		rawDigest = digest(raw)
	}
	n, established, err := c.store.UpdateHeartbeat(
		ctx, id, rawDigest, h.VolumeID, h.Endpoint, h.Epoch, h.Boot, h.Version,
		h.Features, h.Healthy, h.Gateway.Limits == limits, expires, acks,
	)
	if err != nil {
		return out, err
	}
	out.Status = n.Status
	if n.Status == Pending {
		return out, nil
	}
	h.Received = nil
	data, err := json.Marshal(liveNode{Heartbeat: h, Last: now})
	if err != nil || c.cache.Put(ctx, "heartbeat:"+id, string(data), heartbeatTTL) != nil {
		return dto.Policy{}, notReady()
	}
	out.Expires = expires
	outstanding := func() ([]Assignment, error) {
		return c.store.PendingAssignments(ctx, id, n.Epoch, h.Boot, 128)
	}
	pending, err := outstanding()
	if err != nil {
		return dto.Policy{}, err
	}
	if established && h.Healthy && h.Gateway.Limits == limits && n.Status != Checking && len(pending) == 0 {
		select {
		case <-ctx.Done():
			return dto.Policy{}, ctx.Err()
		case <-c.signal(id):
			pending, err = outstanding()
			if err != nil {
				return dto.Policy{}, err
			}
		case <-time.After(4 * time.Second):
		}
	}
	out.Leases = make([]dto.AssignmentLease, len(pending))
	for i, a := range pending {
		out.Leases[i] = dto.AssignmentLease{
			Delivery:  a.Delivery,
			Rules:     c.policy.RulesFor(admission.Scope{Namespace: a.Namespace, Key: a.Subject}),
			Subject:   a.Subject,
			Namespace: a.Namespace,
			NodeID:    a.NodeID,
			Epoch:     a.Epoch,
		}
	}
	signing := c.signer.Load()
	out.PublicKey = signing.key.Public().(ed25519.PublicKey)
	if time.Now().Before(signing.until) {
		out.PriorKey, out.PriorUntil = signing.prior, signing.until
	}
	if c.assets != nil {
		out.Assets = c.assets.Revisions()
	}
	out.Limits = c.policy.Admission().Snapshot().Limits
	if c.tokens != nil {
		revs, rErr := c.tokens.ActiveRevokedIDs(ctx, now.Add(-accessLifetime-time.Minute))
		if rErr != nil {
			return dto.Policy{}, rErr
		}
		out.Revoked = revs
	}
	out.Probes = c.monitor.dispatch(n, h.Boot)
	if len(out.Probes) == probeBatch {
		c.wake(id)
	}
	return out, nil
}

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
	priorPub := old.key.Public().(ed25519.PublicKey)
	next := &signingKeys{
		id:    digest(string(pub)),
		key:   priv,
		prior: priorPub,
		until: time.Now().UTC().Add(accessLifetime + time.Minute),
	}
	var sealedSeed []byte
	if c.seal != nil {
		sealedSeed = c.seal.Seal(nil, nil, priv.Seed(), []byte(c.id+"/seed"))
	}
	if err := c.store.RotateClusterKey(ctx, c.id, priorPub, pub, sealedSeed, next.until, next.id, old.id); err != nil {
		return "", err
	}
	c.signer.Store(next)
	c.NotifyWorkers()
	if err := os.Remove(c.keyPath(next.prior)); err != nil && !os.IsNotExist(err) {
		return next.id, errors.New("signing key rotated but prior seed could not be removed")
	}
	return next.id, nil
}

func (c *Controller) Revocations(ctx context.Context, tokens []authcontract.Token) error {
	now := time.Now().UTC()
	var recent []*sandbox.RevocationStatus
	for i := range tokens {
		t := &tokens[i]
		if !t.CanAccess(authcontract.Business) || t.RevokedAt == nil {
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
	if len(recent) == 0 || c.tokens == nil {
		return nil
	}
	ids, err := c.tokens.ActiveRevokedIDs(ctx, now.Add(-accessLifetime-time.Minute))
	if err != nil {
		return err
	}
	hash := revocationDigest(ids)
	allNodes, err := c.store.ListMonitorNodes(ctx)
	if err != nil {
		return err
	}
	cutoff := now.Add(-5 * time.Second)
	activeNodes := 0
	confirmed := 0
	for _, n := range allNodes {
		if n.LeaseUntil == nil || !n.LeaseUntil.After(cutoff) {
			continue
		}
		activeNodes++
		h, err := c.live(ctx, n.ID)
		if err == nil && h != nil && h.Epoch == n.Epoch && h.Revocations == hash {
			confirmed++
		}
	}
	for _, r := range recent {
		r.Workers = activeNodes
		r.Confirmed = confirmed
	}
	return nil
}

func (c *Controller) InvalidateLeases(ctx context.Context, scope admission.Scope) error {
	return c.store.InvalidateAssignments(ctx, scope)
}

func (c *Controller) Owner(ctx context.Context, key string) (contract.AssignmentInfo, error) {
	a, err := c.store.GetAssignment(ctx, key)
	if err != nil {
		return contract.AssignmentInfo{}, err
	}
	return contract.AssignmentInfo{
		Subject:   a.Subject,
		Namespace: a.Namespace,
		NodeID:    a.NodeID,
		Epoch:     a.Epoch,
	}, nil
}
