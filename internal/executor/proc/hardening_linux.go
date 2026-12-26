//go:build linux

package proc

import (
	"encoding/binary"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

const (
	capNetAdmin          = 12
	prCapBSetDrop        = 24
	prCapAmbient         = 47
	prCapAmbientClearAll = 4
	linuxCapVersion3     = 0x20080522
	rtnUnreachable       = 7
	rtProtStatic         = 4
	rtScopeUniverse      = 0
	rtTableMain          = 254
	rtaDst               = 1
)

type capUserHeader struct {
	version uint32
	pid     int32
}

type capUserData struct {
	effective   uint32
	permitted   uint32
	inheritable uint32
}

// HardenContainerStartup applies container-local /proc privacy, public_only network
// egress filtering (blocking cloud metadata 169.254.0.0/16 and RFC1918 private ranges),
// and permanently drops CAP_NET_ADMIN before runbox-exec listens on exec.sock.
func HardenContainerStartup(networkMode, tenantMode string, log *slog.Logger) {
	if os.Geteuid() != 0 {
		return
	}
	if log == nil {
		log = slog.Default()
	}

	// Best-effort /proc hidepid=2 in multi-tenant containers so distinct UIDs cannot inspect peers.
	if tenantMode == "multi" {
		_ = syscall.Mount("proc", "/proc", "proc", uintptr(syscall.MS_REMOUNT), "hidepid=2")
	}

	mode := strings.ToLower(strings.TrimSpace(networkMode))
	if mode == "public_only" && !IsGVisor() {
		applyPublicOnlyEgress(log)
	}

	// Always irrevocably drop CAP_NET_ADMIN before accepting any workload traffic.
	dropCapNetAdmin(log)
}

func applyPublicOnlyEgress(log *slog.Logger) {
	resolvers := parseResolvConfNameservers()
	iptablesOK := applyIptablesPublicOnly(resolvers)

	// Always install kernel route-level blackholes for cloud metadata (169.254.169.254)
	// and non-bridge private ranges even in minimal images without iptables installed.
	gwIP, bridgeNet := detectDefaultGatewayIPv4()
	for _, resolver := range resolvers {
		ip4 := resolver.To4()
		if ip4 == nil || ip4.IsLoopback() {
			continue
		}
		if bridgeNet != nil && bridgeNet.Contains(ip4) {
			continue
		}
		if gwIP != nil && isPrivateOrCGNAT(ip4) {
			_ = addNetlinkHostRouteVia(ip4, gwIP)
		}
	}

	blockedCIDRs := []string{
		"169.254.0.0/16", // Cloud metadata SSRF (AWS/GCP/Azure/Aliyun/Tencent 169.254.169.254)
		"10.0.0.0/8",     // RFC1918 Class A
		"192.168.0.0/16", // RFC1918 Class C
		"100.64.0.0/10",  // Carrier-grade NAT / cloud internal services
	}
	if iptablesOK || bridgeNet == nil || !overlaps172Private(bridgeNet) {
		blockedCIDRs = append(blockedCIDRs, "172.16.0.0/12")
	} else {
		// Exclude the container's own /16 Docker bridge subnet so gateway ARP stays reachable
		// when iptables is absent, while blocking all other 172.16..172.31 /16 networks.
		for secondOctet := 16; secondOctet <= 31; secondOctet++ {
			candidate := net.IPv4(172, byte(secondOctet), 0, 0)
			if bridgeNet.Contains(candidate) {
				continue
			}
			blockedCIDRs = append(blockedCIDRs, "172."+strconv.Itoa(secondOctet)+".0.0/16")
		}
	}

	applied := 0
	for _, cidr := range blockedCIDRs {
		if addNetlinkUnreachableRoute(cidr) == nil {
			applied++
		}
	}
	log.Info("applied public_only network egress filter", "iptables", iptablesOK, "unreachable_routes", applied)
}

func applyIptablesPublicOnly(resolvers []net.IP) bool {
	bin, err := exec.LookPath("iptables")
	if err != nil {
		return false
	}
	run := func(args ...string) error {
		return exec.Command(bin, args...).Run()
	}
	if run("-A", "OUTPUT", "-o", "lo", "-j", "ACCEPT") != nil {
		return false
	}
	_ = run("-A", "OUTPUT", "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-j", "ACCEPT")
	_ = run("-A", "OUTPUT", "-m", "state", "--state", "ESTABLISHED,RELATED", "-j", "ACCEPT")
	for _, ns := range resolvers {
		if ip4 := ns.To4(); ip4 != nil {
			_ = run("-A", "OUTPUT", "-d", ip4.String()+"/32", "-p", "udp", "--dport", "53", "-j", "ACCEPT")
			_ = run("-A", "OUTPUT", "-d", ip4.String()+"/32", "-p", "tcp", "--dport", "53", "-j", "ACCEPT")
		}
	}
	for _, cidr := range []string{
		"169.254.0.0/16",
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"100.64.0.0/10",
		"127.0.0.0/8",
	} {
		_ = run("-A", "OUTPUT", "-d", cidr, "-j", "REJECT")
	}
	if ip6bin, err6 := exec.LookPath("ip6tables"); err6 == nil {
		_ = exec.Command(ip6bin, "-A", "OUTPUT", "-o", "lo", "-j", "ACCEPT").Run()
		_ = exec.Command(ip6bin, "-A", "OUTPUT", "-d", "fc00::/7", "-j", "REJECT").Run()
		_ = exec.Command(ip6bin, "-A", "OUTPUT", "-d", "fe80::/10", "-j", "REJECT").Run()
	}
	return true
}

func parseResolvConfNameservers() []net.IP {
	raw, err := os.ReadFile("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	var out []net.IP
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "nameserver" {
			if ip := net.ParseIP(fields[1]); ip != nil {
				out = append(out, ip)
			}
		}
	}
	return out
}

func isPrivateOrCGNAT(ip4 net.IP) bool {
	if ip4 == nil {
		return false
	}
	if ip4.IsPrivate() || ip4.IsLinkLocalUnicast() {
		return true
	}
	return ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127
}

func overlaps172Private(n *net.IPNet) bool {
	ip4 := n.IP.To4()
	return ip4 != nil && ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31
}

func detectDefaultGatewayIPv4() (net.IP, *net.IPNet) {
	raw, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return nil, nil
	}
	var gw net.IP
	var linkNet *net.IPNet
	for i, line := range strings.Split(string(raw), "\n") {
		if i == 0 {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 8 {
			continue
		}
		dstU, e1 := strconv.ParseUint(fields[1], 16, 32)
		gwU, e2 := strconv.ParseUint(fields[2], 16, 32)
		maskU, e3 := strconv.ParseUint(fields[7], 16, 32)
		if e1 != nil || e2 != nil || e3 != nil {
			continue
		}
		var dstB, gwB, maskB [4]byte
		binary.LittleEndian.PutUint32(dstB[:], uint32(dstU))
		binary.LittleEndian.PutUint32(gwB[:], uint32(gwU))
		binary.LittleEndian.PutUint32(maskB[:], uint32(maskU))
		if dstU == 0 && maskU == 0 && gwU != 0 {
			gw = net.IPv4(gwB[0], gwB[1], gwB[2], gwB[3]).To4()
		} else if gwU == 0 && dstB[0] != 127 && maskU != 0 {
			linkNet = &net.IPNet{
				IP:   net.IPv4(dstB[0], dstB[1], dstB[2], dstB[3]).To4(),
				Mask: net.IPv4Mask(maskB[0], maskB[1], maskB[2], maskB[3]),
			}
		}
	}
	return gw, linkNet
}

func addNetlinkUnreachableRoute(cidr string) error {
	_, ipNet, err := net.ParseCIDR(cidr)
	if err != nil {
		return err
	}
	ip4 := ipNet.IP.To4()
	if ip4 == nil {
		return nil
	}
	ones, _ := ipNet.Mask.Size()
	return sendNetlinkIPv4Route(ip4, byte(ones), rtnUnreachable, nil)
}

func addNetlinkHostRouteVia(dstIP4, gwIP4 net.IP) error {
	return sendNetlinkIPv4Route(dstIP4.To4(), 32, syscall.RTN_UNICAST, gwIP4.To4())
}

func sendNetlinkIPv4Route(dstIP4 net.IP, prefixLen, routeType byte, gwIP4 net.IP) error {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW, syscall.NETLINK_ROUTE)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	if err := syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		return err
	}

	// nlmsghdr (16) + rtmsg (12) + RTA_DST (8) [+ RTA_GATEWAY (8)]
	msgLen := 16 + 12 + 8
	if gwIP4 != nil {
		msgLen += 8
	}
	buf := make([]byte, msgLen)
	binary.LittleEndian.PutUint32(buf[0:4], uint32(msgLen))
	binary.LittleEndian.PutUint16(buf[4:6], syscall.RTM_NEWROUTE)
	binary.LittleEndian.PutUint16(buf[6:8], syscall.NLM_F_REQUEST|syscall.NLM_F_CREATE|syscall.NLM_F_REPLACE|syscall.NLM_F_ACK)
	binary.LittleEndian.PutUint32(buf[8:12], 1)

	// rtmsg
	buf[16] = syscall.AF_INET
	buf[17] = prefixLen
	buf[19] = 0
	buf[20] = rtTableMain
	buf[21] = rtProtStatic
	buf[22] = rtScopeUniverse
	buf[23] = routeType

	// rtattr RTA_DST
	binary.LittleEndian.PutUint16(buf[28:30], 8)
	binary.LittleEndian.PutUint16(buf[30:32], rtaDst)
	copy(buf[32:36], dstIP4[:4])

	if gwIP4 != nil {
		// rtattr RTA_GATEWAY (5)
		binary.LittleEndian.PutUint16(buf[36:38], 8)
		binary.LittleEndian.PutUint16(buf[38:40], 5)
		copy(buf[40:44], gwIP4[:4])
	}

	if err := syscall.Sendto(fd, buf, 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK}); err != nil {
		return err
	}
	resp := make([]byte, 256)
	n, _, err := syscall.Recvfrom(fd, resp, 0)
	if err != nil || n < 20 {
		return err
	}
	nlType := binary.LittleEndian.Uint16(resp[4:6])
	if nlType == syscall.NLMSG_ERROR {
		errno := int32(binary.LittleEndian.Uint32(resp[16:20]))
		if errno != 0 {
			return syscall.Errno(-errno)
		}
	}
	return nil
}

func dropCapNetAdmin(log *slog.Logger) {
	_, _, _ = syscall.RawSyscall6(syscall.SYS_PRCTL, prCapBSetDrop, capNetAdmin, 0, 0, 0, 0)
	_, _, _ = syscall.RawSyscall6(syscall.SYS_PRCTL, prCapAmbient, prCapAmbientClearAll, 0, 0, 0, 0)

	hdr := capUserHeader{version: linuxCapVersion3, pid: 0}
	var data [2]capUserData
	_, _, errno := syscall.RawSyscall(
		syscall.SYS_CAPGET,
		uintptr(unsafe.Pointer(&hdr)),
		uintptr(unsafe.Pointer(&data[0])),
		0,
	)
	if errno != 0 {
		return
	}
	mask := ^uint32(1 << capNetAdmin)
	if data[0].effective&uint32(1<<capNetAdmin) == 0 &&
		data[0].permitted&uint32(1<<capNetAdmin) == 0 &&
		data[0].inheritable&uint32(1<<capNetAdmin) == 0 {
		return
	}
	data[0].effective &= mask
	data[0].permitted &= mask
	data[0].inheritable &= mask
	_, _, setErr := syscall.RawSyscall(
		syscall.SYS_CAPSET,
		uintptr(unsafe.Pointer(&hdr)),
		uintptr(unsafe.Pointer(&data[0])),
		0,
	)
	if setErr != 0 {
		log.Warn("failed to drop CAP_NET_ADMIN", "errno", setErr)
	}
}

type cgroupCounters struct {
	hasOOM  bool
	oomKill uint64
	hasPIDs bool
	pidsMax uint64
}

func readCgroupCounters() cgroupCounters {
	var out cgroupCounters
	if raw, err := os.ReadFile("/sys/fs/cgroup/memory.events"); err == nil {
		if v, ok := parseKeyCounter(string(raw), "oom_kill"); ok {
			out.hasOOM = true
			out.oomKill = v
		}
	} else if raw1, err1 := os.ReadFile("/sys/fs/cgroup/memory/memory.oom_control"); err1 == nil {
		if v, ok := parseKeyCounter(string(raw1), "oom_kill"); ok {
			out.hasOOM = true
			out.oomKill = v
		}
	}
	if raw, err := os.ReadFile("/sys/fs/cgroup/pids.events"); err == nil {
		if v, ok := parseKeyCounter(string(raw), "max"); ok {
			out.hasPIDs = true
			out.pidsMax = v
		}
	}
	return out
}

func parseKeyCounter(content, key string) (uint64, bool) {
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == key {
			if n, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
				return n, true
			}
		}
	}
	return 0, false
}

func wasKilledBySIGKILL(exitErr *exec.ExitError) bool {
	if exitErr == nil {
		return false
	}
	if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() && ws.Signal() == syscall.SIGKILL {
		return true
	}
	return exitErr.ExitCode() == 137
}
