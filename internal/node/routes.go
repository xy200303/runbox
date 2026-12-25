package node

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/internal/scheduler"
	"github.com/xy200303/runbox/sdk/go"
)

type claims struct {
	jwt.RegisteredClaims
	Purpose     string   `json:"purpose"`
	Parent      string   `json:"parent"`
	Namespace   string   `json:"namespace,omitempty"`
	Epoch       string   `json:"epoch"`
	Volume      string   `json:"volume"`
	Isolation   string   `json:"isolation,omitempty"`
	Stateless   bool     `json:"stateless,omitempty"`
	OneShot     bool     `json:"one_shot,omitempty"`
	Permissions []string `json:"permissions"`
}

func (c *Controller) assign(ctx context.Context, sub, ns string, required []string) (Assignment, error) {
	var found Assignment
	db := c.db.WithContext(ctx)
	err := db.First(&found, "subject = ?", sub).Error
	if err == nil {
		return found, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return found, err
	}
	options, err := c.Nodes(ctx)
	if err != nil {
		return found, err
	}
	rules := c.settings.RulesFor(resource.Scope{Key: sub, Namespace: ns})
	if resource.NeedsKernel(rules) {
		required = append(slices.Clone(required), "identity_cgroup_v2")
	}
	if resource.NeedsNetwork(rules) {
		required = append(required, "identity_network")
	}
	chosen, ok := scheduler.Choose(options, required)
	if !ok {
		return found, sandbox.NewError(503, "no_worker", "no ready worker with sufficient capacity")
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		var n Node
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&n, "id = ?", chosen.ID).Error; err != nil {
			return err
		}
		if n.Status != Ready || n.LeaseUntil == nil || !n.LeaseUntil.After(time.Now()) {
			return notReady()
		}
		a := Assignment{Subject: sub, Namespace: ns, NodeID: n.ID, Epoch: n.Epoch, Delivery: rand.Text()}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&a).Error; err != nil {
			return err
		}
		return tx.First(&found, "subject = ?", sub).Error
	})
	return found, err
}

// Resolve uses the database only at the control-plane boundary. A worker
// explicitly acknowledges the subject before a persistent credential is issued.
func (c *Controller) Resolve(ctx context.Context, parent auth.Token, id sandbox.Identity, required []string) (sandbox.Route, error) {
	return c.ResolveWithOptions(ctx, parent, id, sandbox.ResolveRequest{RequiredFeatures: required})
}

// ResolveWithOptions supports per-call isolation overrides and stateless ephemeral placement.
func (c *Controller) ResolveWithOptions(ctx context.Context, parent auth.Token, id sandbox.Identity, opts sandbox.ResolveRequest) (sandbox.Route, error) {
	var route sandbox.Route
	if !parent.Allows(id.Namespace) || parent.Purpose != auth.Business {
		return route, sandbox.Forbidden("not authorized for namespace")
	}
	if !parent.Has(auth.Read) && !parent.Has(auth.Write) && !parent.Has(auth.Execute) && !parent.Has(auth.DeleteWorkspace) {
		return route, sandbox.Forbidden("workspace permission required")
	}
	required := opts.RequiredFeatures
	if len(required) > 64 {
		return route, sandbox.BadRequest("too many feature requirements")
	}
	if opts.Isolation != "" && !sandbox.ValidIsolation(opts.Isolation) {
		return route, sandbox.BadRequest("isolation must be shared, dedicated or ephemeral")
	}
	if opts.Stateless && opts.Isolation != "" && opts.Isolation != sandbox.IsolationEphemeral {
		return route, sandbox.BadRequest("stateless placement requires ephemeral isolation")
	}
	if opts.Stateless {
		return c.resolveStateless(ctx, parent, id.Namespace, required)
	}
	sub, err := id.CanonicalKey()
	if err != nil {
		return route, err
	}
	a, err := c.assign(ctx, sub, id.Namespace, required)
	if err != nil {
		return route, err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	db := c.db.WithContext(ctx)
	var signing *signingKeys
	for delay := 10 * time.Millisecond; ; delay = min(200*time.Millisecond, delay*2) {
		if a.Namespace != id.Namespace {
			return route, notReady()
		}
		h, err := c.live(ctx, a.NodeID)
		if err != nil || h == nil || !h.Healthy || h.Epoch != a.Epoch {
			return route, notReady()
		}
		signing = c.signer.Load()
		if a.Receipt == h.Boot && h.KeyID == signing.id {
			if a.PolicyFailed {
				return route, sandbox.NewError(503, "missing_capability", "assigned worker cannot enforce the requested resources")
			}
			break
		}
		c.wake(a.NodeID)
		select {
		case <-ctx.Done():
			return route, notReady()
		case <-time.After(delay):
		}
		if err := db.First(&a, "subject = ?", sub).Error; err != nil {
			return route, notReady()
		}
	}
	var n Node
	if db.First(&n, "id = ?", a.NodeID).Error != nil || n.Epoch != a.Epoch || (n.Status != Ready && n.Status != Draining) || n.LeaseUntil == nil || !n.LeaseUntil.After(time.Now()) {
		return route, notReady()
	}
	if slices.ContainsFunc(required, func(feature string) bool { return !n.Features[feature] }) {
		return route, sandbox.Conflict("missing_features", "assigned worker lacks a required feature")
	}
	tier := opts.Isolation
	if tier == "" {
		rules := c.settings.RulesFor(resource.Scope{Key: sub, Namespace: id.Namespace})
		tier = sandbox.IsolationFromPolicy(rules["isolation_mode"])
	}
	oneShot := tier == sandbox.IsolationEphemeral
	return c.signRoute(db, signing, parent, n, sub, a.Namespace, tier, false, oneShot)
}

func (c *Controller) resolveStateless(ctx context.Context, parent auth.Token, namespace string, required []string) (sandbox.Route, error) {
	options, err := c.Nodes(ctx)
	if err != nil {
		return sandbox.Route{}, err
	}
	chosen, ok := scheduler.Choose(options, required)
	if !ok {
		return sandbox.Route{}, sandbox.NewError(503, "no_worker", "no ready worker with sufficient capacity")
	}
	db := c.db.WithContext(ctx)
	var n Node
	if db.First(&n, "id = ?", chosen.ID).Error != nil || n.Status != Ready || n.LeaseUntil == nil || !n.LeaseUntil.After(time.Now()) {
		return sandbox.Route{}, notReady()
	}
	var rnd [32]byte
	_, _ = rand.Read(rnd[:])
	tempSub := hex.EncodeToString(rnd[:])
	signing := c.signer.Load()
	return c.signRoute(db, signing, parent, n, tempSub, namespace, sandbox.IsolationEphemeral, true, true)
}

func (c *Controller) signRoute(db *gorm.DB, signing *signingKeys, parent auth.Token, n Node, sub, namespace, tier string, stateless, oneShot bool) (sandbox.Route, error) {
	var route sandbox.Route
	now := time.Now().UTC().Truncate(time.Second)
	expires := now.Add(accessLifetime)
	if parent.ExpiresAt != nil && parent.ExpiresAt.Before(expires) {
		expires = parent.ExpiresAt.Truncate(time.Second)
	}
	if !expires.After(now) {
		return route, sandbox.Unauthorized("token expired")
	}
	var valid int64
	if db.Model(&auth.Token{}).Where("id = ? AND revoked_at IS NULL", parent.ID).Count(&valid).Error != nil {
		return route, notReady()
	}
	if valid != 1 {
		return route, sandbox.Unauthorized("token revoked")
	}
	payload := claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: c.id, Subject: sub, Audience: jwt.ClaimStrings{n.ID}, ID: rand.Text(),
			IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(expires),
		},
		Purpose:     "worker_access",
		Parent:      parent.ID,
		Namespace:   namespace,
		Epoch:       n.Epoch,
		Volume:      n.VolumeID,
		Isolation:   tier,
		Stateless:   stateless,
		OneShot:     oneShot,
		Permissions: parent.Permissions,
	}
	token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, payload)
	token.Header["typ"] = "runbox-access+jwt"
	token.Header["kid"] = signing.id
	raw, err := token.SignedString(signing.key)
	if err != nil {
		return route, notReady()
	}
	return sandbox.Route{
		NodeID:      n.ID,
		Endpoint:    n.Endpoint,
		Isolation:   tier,
		OneShot:     oneShot,
		Stateless:   stateless,
		AccessToken: raw,
		ExpiresIn:   int(expires.Sub(now) / time.Second),
	}, nil
}

func verify(raw string, state *snapshot, member Membership, volume string) (claims, error) {
	return verifyPurpose(raw, "worker_access", state, member, volume)
}

func verifyPurpose(raw, expectedPurpose string, state *snapshot, member Membership, volume string) (claims, error) {
	var payload claims
	invalid := sandbox.Unauthorized("invalid or expired worker access token")
	if len(state.key) != ed25519.PublicKeySize || len(raw) > 8192 {
		return claims{}, invalid
	}
	parsed, err := jwt.ParseWithClaims(raw, &payload, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodEdDSA || t.Header["typ"] != "runbox-access+jwt" {
			return nil, invalid
		}
		kid, ok := t.Header["kid"].(string)
		if !ok {
			return nil, invalid
		}
		if kid == state.keyID {
			return state.key, nil
		}
		if len(state.prior) == ed25519.PublicKeySize && time.Now().Before(state.priorUntil) && kid == digest(string(state.prior)) {
			return state.prior, nil
		}
		return nil, invalid
	}, jwt.WithValidMethods([]string{"EdDSA"}), jwt.WithIssuer(member.ClusterID), jwt.WithAudience(member.NodeID), jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	if err != nil || !parsed.Valid || len(payload.Audience) != 1 || payload.IssuedAt == nil || payload.ExpiresAt.Sub(payload.IssuedAt.Time) > accessLifetime ||
		payload.Volume != volume || payload.Purpose != expectedPurpose || payload.Parent == "" || payload.Epoch != member.Epoch ||
		!sandbox.ValidKey(payload.Subject) || (payload.Namespace != "" && !sandbox.ValidNamespace(payload.Namespace)) {
		return claims{}, invalid
	}
	return payload, nil
}
