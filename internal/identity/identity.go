// Package identity manages stable UID assignments for Runbox callers.
package identity

import (
	"context"

	"github.com/xy200303/runbox/sdk/go"
)

// Caller binds a validated SDK identity to the key used for
// directory names and persisted records.
type Caller struct {
	id            sandbox.Identity
	key           string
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

func (c Caller) Key() string { return c.key }

type verifiedKey struct{}

// WithVerified binds a server-verified subject, never a client-supplied
// workspace key. A positive limit narrows the subject to a file transfer.
func WithVerified(ctx context.Context, key, namespace string, limit int64) (context.Context, error) {
	if !sandbox.ValidKey(key) || (namespace != "" && !sandbox.ValidNamespace(namespace)) || limit < 0 {
		return nil, sandbox.Unauthorized("invalid delegated identity")
	}
	c := Caller{id: sandbox.Identity{Namespace: namespace}, key: key, transferLimit: limit}
	return context.WithValue(ctx, verifiedKey{}, c), nil
}

// WithDelegated binds a host-verified subject and assigned Linux UID for a
// stateless container executor.
func WithDelegated(ctx context.Context, key, namespace string, uid int, limit int64) (context.Context, error) {
	if !sandbox.ValidKey(key) || (namespace != "" && !sandbox.ValidNamespace(namespace)) || uid < 0 || limit < 0 {
		return nil, sandbox.Unauthorized("invalid delegated identity")
	}
	c := Caller{id: sandbox.Identity{Namespace: namespace}, key: key, uid: uid, transferLimit: limit}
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

func (c Caller) Namespace() string    { return c.id.Namespace }
func (c Caller) TransferLimit() int64 { return c.transferLimit }
func (c Caller) UID() int             { return c.uid }
