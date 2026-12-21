// Package identity manages stable UID assignments for Runbox callers.
package identity

import (
	"github.com/xy200303/runbox/sdk/go"
)

// Caller binds a validated SDK identity to the key used for locks,
// directory names and persisted records.
type Caller struct {
	id  sandbox.Identity
	key string
}

func Resolve(id sandbox.Identity) (Caller, error) {
	key, err := id.CanonicalKey()
	if err != nil {
		return Caller{}, err
	}
	return Caller{id: id, key: key}, nil
}

func (c Caller) Key() string { return c.key }
