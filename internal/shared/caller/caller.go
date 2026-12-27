// Package caller carries verified workspace identity, group, UID, and space policy in request contexts.
package caller

import (
	"context"
	"slices"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// Caller binds a validated SDK identity to the canonical key used for workspace directories.
type Caller struct {
	createOnly    bool
	id            sandbox.Identity
	key           string
	workspaceDir  string
	transferLimit int64
	uid           int
}

func Resolve(id sandbox.Identity) (Caller, error) {
	key, err := id.CanonicalKey()
	if err != nil {
		return Caller{}, err
	}
	return Caller{id: id, key: key}, nil
}

func ResolveContext(ctx context.Context, id sandbox.Identity) (Caller, error) {
	if ctx.Err() != nil {
		return Caller{}, sandbox.NewError(408, "canceled", "request canceled")
	}
	if c, ok := Verified(ctx); ok {
		if id.ID != "" || id.Namespace != c.Namespace() || (id.Group != "" && id.Group != c.Group() && !(id.Group == "default" && c.Group() == "")) {
			return Caller{}, sandbox.Forbidden("cannot override delegated identity")
		}
		return c, nil
	}
	return Resolve(id)
}

// WithCreateOnly narrows a verified transfer to creating a new file.
func WithCreateOnly(ctx context.Context) context.Context {
	c, ok := Verified(ctx)
	if !ok {
		return ctx
	}
	c.createOnly = true
	return context.WithValue(ctx, verifiedKey{}, c)
}
func (c Caller) CreateOnly() bool           { return c.createOnly }
func (c Caller) Key() string                { return c.key }
func (c Caller) Identity() sandbox.Identity { return c.id }
func (c Caller) Group() string              { return c.id.Group }
func (c Caller) EffectiveGroup() string {
	if c.id.Group == "" {
		return "default"
	}
	return c.id.Group
}
func (c Caller) Namespace() string                  { return c.id.Namespace }
func (c Caller) WorkspaceDir() string               { return c.workspaceDir }
func (c Caller) WithWorkspaceDir(dir string) Caller { c.workspaceDir = dir; return c }
func (c Caller) TransferLimit() int64               { return c.transferLimit }
func (c Caller) UID() int                           { return c.uid }

type verifiedKey struct{}

// WithVerified binds a server-verified subject. A positive limit narrows the subject to a file transfer.
func WithVerified(ctx context.Context, key, namespace string, limit int64) (context.Context, error) {
	return WithVerifiedGroup(ctx, key, "", namespace, limit)
}

// WithVerifiedGroup binds a server-verified subject, group, and namespace.
func WithVerifiedGroup(ctx context.Context, key, group, namespace string, limit int64) (context.Context, error) {
	if !sandbox.ValidKey(key) || (group != "" && !sandbox.ValidNamespace(group)) || (namespace != "" && !sandbox.ValidNamespace(namespace)) || limit < 0 {
		return nil, sandbox.Unauthorized("invalid delegated identity")
	}
	c := Caller{id: sandbox.Identity{Group: group, Namespace: namespace}, key: key, transferLimit: limit}
	return context.WithValue(ctx, verifiedKey{}, c), nil
}

// WithDelegated binds a host-verified subject and assigned Linux UID for a stateless container executor.
func WithDelegated(ctx context.Context, key, namespace string, uid int, limit int64) (context.Context, error) {
	return WithDelegatedGroup(ctx, key, "", namespace, uid, limit)
}

// WithDelegatedGroup binds a host-verified subject, group, namespace, and assigned Linux UID.
func WithDelegatedGroup(ctx context.Context, key, group, namespace string, uid int, limit int64) (context.Context, error) {
	if !sandbox.ValidKey(key) || (group != "" && !sandbox.ValidNamespace(group)) || (namespace != "" && !sandbox.ValidNamespace(namespace)) || uid < 0 || limit < 0 {
		return nil, sandbox.Unauthorized("invalid delegated identity")
	}
	c := Caller{id: sandbox.Identity{Group: group, Namespace: namespace}, key: key, uid: uid, transferLimit: limit}
	return context.WithValue(ctx, verifiedKey{}, c), nil
}

func Verified(ctx context.Context) (Caller, bool) {
	c, ok := ctx.Value(verifiedKey{}).(Caller)
	return c, ok
}

type routeHintKey struct{}

type RouteHint struct {
	Isolation string
	Stateless bool
}

func WithRouteHints(ctx context.Context, isolation string, stateless bool) context.Context {
	if isolation == "" && !stateless {
		return ctx
	}
	return context.WithValue(ctx, routeHintKey{}, RouteHint{Isolation: isolation, Stateless: stateless})
}

func RouteHints(ctx context.Context) (RouteHint, bool) {
	h, ok := ctx.Value(routeHintKey{}).(RouteHint)
	return h, ok
}

type spaceCtxKey struct{}

// WithSpace attaches a GroupSpec/SpaceSpec to ctx for group-scoped requests.
func WithSpace(ctx context.Context, sp sandbox.SpaceSpec) context.Context {
	return context.WithValue(ctx, spaceCtxKey{}, sp)
}

// SpaceFromContext returns the GroupSpec/SpaceSpec attached to ctx, if any.
func SpaceFromContext(ctx context.Context) (sandbox.SpaceSpec, bool) {
	sp, ok := ctx.Value(spaceCtxKey{}).(sandbox.SpaceSpec)
	return sp, ok
}

// Permissions carries granted permission strings and Casbin role/groups for an authenticated caller.
type Permissions struct {
	ID          string
	Name        string
	Role        string
	Groups      []string
	IsMaster    bool
	Permissions []string
	Namespaces  []string
	SpaceSpec   sandbox.SpaceSpec
}

func (p Permissions) Has(perm string) bool {
	if perm == "" || p.IsMaster {
		return true
	}
	return slices.Contains(p.Permissions, perm)
}

func (p Permissions) Allows(ns string) bool {
	if p.IsMaster || len(p.Namespaces) == 0 {
		return true
	}
	return slices.Contains(p.Namespaces, ns)
}
