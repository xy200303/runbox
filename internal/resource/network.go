package resource

import (
	"errors"
	"net/netip"
	"strings"

	"github.com/xy200303/runbox/sdk/go"
)

// NetworkConfig comes from the trusted operator. No request may supply an
// object path or change the protection rules for the management network.
type NetworkConfig struct {
	Object         string
	AllowCIDRs     string
	ProtectedCIDRs string
}

type NetworkLimits struct {
	Ingress, Egress uint64
	Mode            uint32
	Padding         uint32
}

func (l NetworkLimits) Required() bool { return l != (NetworkLimits{}) }

type Capabilities struct {
	Kernel  bool
	Network bool
}

func (c Capabilities) Check(v sandbox.PolicyValues) error {
	var b Budget
	b.apply(v)
	if b.Kernel.Network.Required() && !c.Network {
		return sandbox.Conflict("missing_capability", "network policy requires the delegated cgroup network filter")
	}
	if b.Kernel.Required() && !c.Kernel {
		return sandbox.Conflict("missing_capability", "identity resource limits require a delegated cgroup v2 subtree")
	}
	return nil
}

type networkController interface {
	Set(dir string, limits NetworkLimits) (uint64, error)
	Usage(id uint64) *sandbox.NetworkUsage
	Remove(id uint64)
	Close()
}

func parseCIDRs(raw string) ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	if raw == "" {
		return prefixes, nil
	}
	for _, part := range strings.Split(raw, ",") {
		p, err := netip.ParsePrefix(strings.TrimSpace(part))
		if err != nil || p != p.Masked() || p.Addr().Is4In6() {
			return nil, errors.New("expected canonical IPv4 or IPv6 network prefixes")
		}
		prefixes = append(prefixes, p)
	}
	return prefixes, nil
}

func (g *Groups) EnableNetwork(cfg NetworkConfig) error {
	if cfg.Object == "" {
		if cfg.AllowCIDRs != "" || cfg.ProtectedCIDRs != "" {
			return errors.New("network CIDRs require RUNBOX_NETWORK_BPF_OBJECT")
		}
		return nil
	}
	if !g.Enabled() {
		return errors.New("network policy requires RUNBOX_CGROUP_ROOT")
	}
	allow, err := parseCIDRs(cfg.AllowCIDRs)
	if err != nil {
		return err
	}
	protected, err := parseCIDRs(cfg.ProtectedCIDRs)
	if err != nil {
		return err
	}
	network, err := openNetwork(g.root, cfg.Object, allow, protected)
	if err != nil {
		return err
	}
	g.network = network
	return nil
}

func (g *Groups) Capabilities() Capabilities {
	return Capabilities{Kernel: g.Enabled(), Network: g.Enabled() && g.network != nil}
}
