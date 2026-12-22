//go:build linux

package resource

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	"github.com/xy200303/runbox/sdk/go"
	"golang.org/x/sys/unix"
)

// Matches deploy/network/policy.bpf.c. One pair of programs serves the entire
// delegated subtree. A missing policy or counter entry denies the packet.
type networkFilter struct {
	objects         *ebpf.Collection
	ingress, egress link.Link
}
type networkPrefix struct {
	Bits    uint32
	Address [16]byte
}
type flow struct{ Accepted, Rejected, Throttled, Credit, LastNS uint64 }
type totals struct {
	Lock, Padding uint32
	In, Out       flow
}

func prefixKey(p netip.Prefix) networkPrefix {
	bits := p.Bits()
	if p.Addr().Is4() {
		bits += 96
	}
	return networkPrefix{Bits: uint32(bits), Address: p.Addr().As16()}
}

func populatePrefixes(m *ebpf.Map, prefixes []netip.Prefix, value uint32) error {
	for _, p := range prefixes {
		if err := m.Put(prefixKey(p), value); err != nil {
			return err
		}
	}
	return nil
}

// Limit public IPv6 to global unicast and exclude special-purpose
// destinations. The protected map always takes precedence over allowlists.
func (n *networkFilter) configure(allow, protected []netip.Prefix) error {
	maps := n.objects.Maps
	for _, name := range []string{"public_ips", "allowlist", "protected_ips", "totals", "rules"} {
		if maps[name] == nil {
			return fmt.Errorf("network BPF map %s missing", name)
		}
	}
	public := []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0"), netip.MustParsePrefix("2000::/3")}
	special, err := parseCIDRs("0.0.0.0/8,10.0.0.0/8,100.64.0.0/10,127.0.0.0/8,169.254.0.0/16,172.16.0.0/12,192.0.0.0/24,192.0.2.0/24,192.88.99.0/24,192.168.0.0/16,198.18.0.0/15,198.51.100.0/24,203.0.113.0/24,224.0.0.0/3,2001::/23,2001:db8::/32,2002::/16,3fff::/20")
	if err != nil {
		return err
	}
	if err = populatePrefixes(maps["public_ips"], public, 1); err != nil {
		return err
	}
	if err = populatePrefixes(maps["public_ips"], special, 0); err != nil {
		return err
	}
	if err = populatePrefixes(maps["allowlist"], allow, 1); err != nil {
		return err
	}
	fixed, err := parseCIDRs("127.0.0.0/8,::1/128,169.254.169.254/32,100.100.100.200/32,168.63.129.16/32,fd00:ec2::254/128")
	if err != nil {
		return err
	}
	protected = append(protected, fixed...)
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return err
	}
	for _, addr := range addrs {
		if ip, ok := addr.(*net.IPNet); ok {
			if a, valid := netip.AddrFromSlice(ip.IP); valid {
				a = a.Unmap()
				protected = append(protected, netip.PrefixFrom(a, a.BitLen()))
			}
		}
	}
	return populatePrefixes(maps["protected_ips"], protected, 1)
}

func openNetwork(root, object string, allow, protected []netip.Prefix) (networkController, error) {
	// Never attach a default-deny filter to the service's own network tree
	// or to an occupied subtree provided by another workload.
	events, err := os.ReadFile(filepath.Join(root, "cgroup.events"))
	if err != nil || !strings.Contains("\n"+string(events), "\npopulated 0\n") || root == "/sys/fs/cgroup" {
		return nil, errors.New("network policy requires an empty dedicated cgroup subtree")
	}
	var stat unix.Stat_t
	if !filepath.IsAbs(object) || unix.Lstat(object, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Uid != 0 || stat.Mode&0022 != 0 {
		return nil, errors.New("RUNBOX_NETWORK_BPF_OBJECT must be a root-owned read-only program")
	}
	spec, err := ebpf.LoadCollectionSpec(object)
	if err != nil {
		return nil, fmt.Errorf("read network program: %w", err)
	}
	collection, err := ebpf.NewCollection(spec)
	if err != nil {
		return nil, fmt.Errorf("load network program: %w", err)
	}
	n := &networkFilter{objects: collection}
	if err = n.configure(allow, protected); err != nil {
		n.Close()
		return nil, err
	}
	attach := func(name string, kind ebpf.AttachType) (link.Link, error) {
		prog := collection.Programs[name]
		if prog == nil {
			return nil, fmt.Errorf("network program %s missing", name)
		}
		return link.AttachCgroup(link.CgroupOptions{Path: root, Attach: kind, Program: prog})
	}
	n.ingress, err = attach("workspace_in", ebpf.AttachCGroupInetIngress)
	if err == nil {
		n.egress, err = attach("workspace_out", ebpf.AttachCGroupInetEgress)
	}
	if err != nil {
		n.Close()
		return nil, fmt.Errorf("attach network program: %w", err)
	}
	return n, nil
}

func (n *networkFilter) Set(dir string, limits NetworkLimits) (uint64, error) {
	h, _, err := unix.NameToHandleAt(unix.AT_FDCWD, dir, 0)
	if err != nil || len(h.Bytes()) != 8 {
		return 0, errors.New("cannot resolve cgroup ID")
	}
	id := binary.NativeEndian.Uint64(h.Bytes())
	if id == 0 {
		return 0, errors.New("empty cgroup ID")
	}
	counters := n.objects.Maps["totals"]
	err = counters.Update(id, totals{}, ebpf.UpdateNoExist)
	if err != nil && !errors.Is(err, ebpf.ErrKeyExist) {
		return 0, err
	}
	created := err == nil
	if err = n.objects.Maps["rules"].Put(id, limits); err != nil {
		if created {
			_ = counters.Delete(id)
		}
		return 0, err
	}
	return id, nil
}

func (n *networkFilter) Usage(id uint64) *sandbox.NetworkUsage {
	var state totals
	var rule NetworkLimits
	if id == 0 || n.objects.Maps["totals"].LookupWithFlags(id, &state, ebpf.LookupLock) != nil ||
		n.objects.Maps["rules"].Lookup(id, &rule) != nil {
		return nil
	}
	return &sandbox.NetworkUsage{
		Mode: rule.Mode, IngressRate: rule.Ingress, EgressRate: rule.Egress,
		IngressBytes: state.In.Accepted, EgressBytes: state.Out.Accepted,
		IngressDropped: state.In.Rejected, EgressDropped: state.Out.Rejected,
		IngressThrottled: state.In.Throttled, EgressThrottled: state.Out.Throttled,
	}
}

func (n *networkFilter) Remove(id uint64) {
	if id == 0 {
		return
	}
	_ = n.objects.Maps["rules"].Delete(id)
	_ = n.objects.Maps["totals"].Delete(id)
}
func (n *networkFilter) Close() {
	if n.ingress != nil {
		_ = n.ingress.Close()
	}
	if n.egress != nil {
		_ = n.egress.Close()
	}
	n.objects.Close()
}
