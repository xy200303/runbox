package service

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	"github.com/golang-jwt/jwt/v5"
	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	"github.com/xy200303/runbox/internal/daemon/module/cluster/dto"
	"github.com/xy200303/runbox/internal/shared/admission"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type claims struct {
	jwt.RegisteredClaims
	Purpose     string   `json:"purpose"`
	Parent      string   `json:"parent"`
	Group       string   `json:"group,omitempty"`
	Namespace   string   `json:"namespace,omitempty"`
	Epoch       string   `json:"epoch"`
	Volume      string   `json:"volume"`
	Isolation   string   `json:"isolation,omitempty"`
	Stateless   bool     `json:"stateless,omitempty"`
	OneShot     bool     `json:"one_shot,omitempty"`
	Permissions []string `json:"permissions"`
}

type snapshot struct {
	keyID, revocations string
	prior              ed25519.PublicKey
	priorUntil         time.Time
	key                ed25519.PublicKey
	until              time.Time
	revoked            map[string]bool
	ready              bool
}

func (c *Controller) assign(ctx context.Context, sub, group, ns string, required []string) (Assignment, error) {
	if group == "" {
		group = authcontract.DefaultGroup
	}
	found, err := c.store.GetAssignment(ctx, sub)
	if err == nil {
		if found.Group == "" {
			if err := c.store.BindAssignmentGroup(ctx, sub, group); err != nil {
				return Assignment{}, err
			}
			found.Group = group
		}
		return found, nil
	}
	var apiErr *sandbox.Error
	if !errors.As(err, &apiErr) || apiErr.Status != 404 {
		return Assignment{}, err
	}
	options, err := c.Nodes(ctx)
	if err != nil {
		return Assignment{}, err
	}
	chosen, ok := Choose(options, required)
	if !ok {
		return Assignment{}, sandbox.NewError(503, "no_worker", "no ready worker with sufficient capacity")
	}
	return c.store.FindOrCreateAssignment(ctx, sub, group, ns, chosen.ID)
}

func (c *Controller) Resolve(ctx context.Context, parent authcontract.Token, id sandbox.Identity, required []string) (sandbox.Route, error) {
	return c.ResolveWithOptions(ctx, parent, id, sandbox.ResolveRequest{RequiredFeatures: required})
}

func (c *Controller) ResolveWithOptions(ctx context.Context, parent authcontract.Token, id sandbox.Identity, opts sandbox.ResolveRequest) (sandbox.Route, error) {
	var route sandbox.Route
	if !parent.Allows(id.Namespace) || !parent.CanAccess(authcontract.Business) {
		return route, sandbox.Forbidden("not authorized for namespace")
	}
	if !parent.Has(authcontract.Read) && !parent.Has(authcontract.Write) && !parent.Has(authcontract.Execute) && !parent.Has(authcontract.DeleteWorkspace) {
		return route, sandbox.Forbidden("workspace permission required")
	}
	required := opts.RequiredFeatures
	if len(required) > 64 {
		return route, sandbox.BadRequest("too many feature requirements")
	}
	if c.assets != nil {
		group := id.Group
		if group == "" {
			group = authcontract.DefaultGroup
		}
		if c.assets.HasMounts(group) && !slices.Contains(required, "group_mounts") {
			required = append(slices.Clone(required), "group_mounts")
		}
	}
	if opts.Isolation != "" && !sandbox.ValidIsolation(opts.Isolation) {
		return route, sandbox.BadRequest("isolation must be shared, dedicated or ephemeral")
	}
	if opts.Stateless && opts.Isolation != "" && opts.Isolation != sandbox.IsolationEphemeral {
		return route, sandbox.BadRequest("stateless placement requires ephemeral isolation")
	}
	if opts.Stateless {
		return c.resolveStateless(ctx, parent, id.Group, id.Namespace, required)
	}
	sub, err := id.CanonicalKey()
	if err != nil {
		return route, err
	}
	a, err := c.assign(ctx, sub, id.Group, id.Namespace, required)
	if err != nil {
		return route, err
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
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
		a, err = c.store.GetAssignment(ctx, sub)
		if err != nil {
			return route, notReady()
		}
	}
	n, err := c.store.GetNode(ctx, a.NodeID)
	if err != nil || n.Epoch != a.Epoch || (n.Status != Ready && n.Status != Draining) || n.LeaseUntil == nil || !n.LeaseUntil.After(time.Now()) {
		return route, notReady()
	}
	if slices.ContainsFunc(required, func(feature string) bool { return !n.Features[feature] }) {
		return route, sandbox.Conflict("missing_features", "assigned worker lacks a required feature")
	}
	tier := opts.Isolation
	if tier == "" {
		rules := c.policy.RulesFor(admission.Scope{Key: sub, Namespace: id.Namespace})
		tier = sandbox.IsolationFromPolicy(rules["isolation_mode"])
	}
	oneShot := tier == sandbox.IsolationEphemeral
	return c.signRoute(ctx, signing, parent, n, sub, id.Group, a.Namespace, tier, false, oneShot)
}

func (c *Controller) resolveStateless(ctx context.Context, parent authcontract.Token, group, namespace string, required []string) (sandbox.Route, error) {
	options, err := c.Nodes(ctx)
	if err != nil {
		return sandbox.Route{}, err
	}
	chosen, ok := Choose(options, required)
	if !ok {
		return sandbox.Route{}, sandbox.NewError(503, "no_worker", "no ready worker with sufficient capacity")
	}
	n, err := c.store.GetNode(ctx, chosen.ID)
	if err != nil || n.Status != Ready || n.LeaseUntil == nil || !n.LeaseUntil.After(time.Now()) {
		return sandbox.Route{}, notReady()
	}
	var rnd [32]byte
	_, _ = rand.Read(rnd[:])
	tempSub := hex.EncodeToString(rnd[:])
	signing := c.signer.Load()
	return c.signRoute(ctx, signing, parent, n, tempSub, group, namespace, sandbox.IsolationEphemeral, true, true)
}

func (c *Controller) signRoute(ctx context.Context, signing *signingKeys, parent authcontract.Token, n NodeMeta, sub, group, namespace, tier string, stateless, oneShot bool) (sandbox.Route, error) {
	var route sandbox.Route
	now := time.Now().UTC().Truncate(time.Second)
	expires := now.Add(accessLifetime)
	if parent.ExpiresAt != nil && parent.ExpiresAt.Before(expires) {
		expires = parent.ExpiresAt.Truncate(time.Second)
	}
	if !expires.After(now) {
		return route, sandbox.Unauthorized("token expired")
	}
	if c.tokens != nil {
		active, err := c.tokens.IsTokenActive(ctx, parent.ID)
		if err != nil {
			return route, notReady()
		}
		if !active {
			return route, sandbox.Unauthorized("token revoked")
		}
	}
	payload := claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    c.id,
			Subject:   sub,
			Audience:  jwt.ClaimStrings{n.ID},
			ID:        rand.Text(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expires),
		},
		Purpose:     "worker_access",
		Parent:      parent.ID,
		Group:       group,
		Namespace:   namespace,
		Epoch:       n.Epoch,
		Volume:      n.VolumeID,
		Isolation:   tier,
		Stateless:   stateless,
		OneShot:     oneShot,
		Permissions: parent.Permissions,
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, payload)
	tok.Header["typ"] = "runbox-access+jwt"
	tok.Header["kid"] = signing.id
	raw, err := tok.SignedString(signing.key)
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

func verifyJWT(raw, expectedPurpose string, state *snapshot, member dto.Membership, volume string) (claims, error) {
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
		!sandbox.ValidKey(payload.Subject) || (payload.Group != "" && !sandbox.ValidNamespace(payload.Group)) || (payload.Namespace != "" && !sandbox.ValidNamespace(payload.Namespace)) {
		return claims{}, invalid
	}
	return payload, nil
}
