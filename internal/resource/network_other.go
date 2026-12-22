//go:build !linux

package resource

import (
	"errors"
	"net/netip"
)

func openNetwork(string, string, []netip.Prefix, []netip.Prefix) (networkController, error) {
	return nil, errors.New("identity network policy requires Linux")
}
