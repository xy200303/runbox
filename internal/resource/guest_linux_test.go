//go:build linux

package resource

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xy200303/runbox/sdk/go"
)

// These tests require the isolated, offline guest created by tests/kernel/run.sh.
// Normal development and CI hosts never run the resource workloads directly.
func guestGroups(t *testing.T) *Groups {
	t.Helper()
	if os.Getenv("RUNBOX_TEST_GUEST") != "1" {
		t.Skip("requires the dedicated kernel test VM")
	}
	if _, err := os.Stat("/runbox-test-guest"); err != nil {
		t.Fatal(err)
	}
	g, err := OpenGroups(os.Getenv("RUNBOX_TEST_CGROUP_ROOT"))
	if err != nil || !g.Enabled() {
		t.Fatalf("guest delegation: %v", err)
	}
	t.Cleanup(g.Close)
	return g
}

func guestLeaf(t *testing.T, g *Groups, name string, k KernelLimits) (string, string) {
	t.Helper()
	key, err := sandbox.NewIdentity(name).CanonicalKey()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := g.Prepare(key, k)
	if err != nil {
		t.Fatal(err)
	}
	return key, dir
}

// Bind before starting so the first instruction is already accounted to the leaf.
func guestCommand(t *testing.T, dir string, uid uint32, args ...string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = []string{"PATH=/bin", "GOMAXPROCS=2"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uid, Gid: uid}}
	done, err := BindGroup(cmd, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(done)
	return cmd
}

func TestDelegatedResourcePressure(t *testing.T) {
	g := guestGroups(t)
	key, dir := guestLeaf(t, g, "limited", KernelLimits{
		PIDs: 1, CPUMillis: 50, MemoryHigh: 8 << 20, MemoryMax: 16 << 20, SwapLimited: true,
	})
	other, peer := guestLeaf(t, g, "peer", KernelLimits{PIDs: 4, MemoryMax: 32 << 20})
	// Bound the workload even if the controller does not apply the expected limit.
	cmd := guestCommand(t, dir, 24001, "/bin/sh", "-c", "while :; do :; done")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	if err := guestCommand(t, dir, 24001, "/bin/true").Run(); !errors.Is(err, syscall.EAGAIN) {
		t.Fatalf("second process should exceed pids.max: %v", err)
	}
	if err := guestCommand(t, peer, 24002, "/bin/true").Run(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		u := g.Usage(key)
		if u != nil && u.CPUThrottledUS != nil && *u.CPUThrottledUS > 0 && u.PIDLimitEvents != nil && *u.PIDLimitEvents > 0 {
			t.Logf("limited identity: cpu throttled %d us, PID limit events %d; peer command succeeded", *u.CPUThrottledUS, *u.PIDLimitEvents)
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("missing cpu.stat or pids.events evidence")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	// Measure memory separately so CPU or memory.high throttling cannot
	// cause the command deadline to fire before the OOM controller.
	if _, err := g.Prepare(key, KernelLimits{MemoryMax: 16 << 20, SwapLimited: true}); err != nil {
		t.Fatal(err)
	}
	// A single 32 MiB read exceeds the 16 MiB memory limit, independent of host RAM.
	mem := guestCommand(t, dir, 24001, "/bin/dd", "if=/dev/zero", "of=/dev/null", "bs=33554432", "count=1")
	if err := mem.Run(); err == nil || mem.ProcessState == nil || mem.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
		t.Fatalf("expected the cgroup to stop the 32 MiB read: %v", err)
	}
	u := g.Usage(key)
	if u == nil || u.OOMKills == nil || *u.OOMKills != 1 || u.MemoryMaxEvents == nil || *u.MemoryMaxEvents == 0 {
		raw, _ := os.ReadFile(dir + "/memory.events")
		t.Fatalf("missing memory.events evidence: %s", raw)
	}
	if err := guestCommand(t, peer, 24002, "/bin/true").Run(); err != nil {
		t.Fatal(err)
	}
	v := g.Usage(other)
	if v == nil || v.OOMKills == nil || *v.OOMKills != 0 || v.PIDLimitEvents == nil || *v.PIDLimitEvents != 0 {
		t.Fatal("peer counters changed")
	}
	t.Logf("limited identity: memory.max events %d, OOM kills %d; peer command succeeded, peer OOM kills %d", *u.MemoryMaxEvents, *u.OOMKills, *v.OOMKills)
	for _, k := range []string{key, other} {
		if err := g.Remove(k); err != nil {
			t.Fatal(err)
		}
	}
}

// The peer uses a local route in the test VM. No guest network device is attached.
func TestDelegatedNetwork(t *testing.T) {
	g := guestGroups(t)
	if err := g.EnableNetwork(NetworkConfig{
		Object: os.Getenv("RUNBOX_TEST_NETWORK_BPF_OBJECT"), AllowCIDRs: "192.0.2.1/32",
	}); err != nil {
		t.Fatalf("load and attach policy: %+v", err)
	}
	if !g.Capabilities().Network {
		t.Fatal("network policy not attached")
	}
	echo, err := net.ListenPacket("udp4", "192.0.2.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		buf := make([]byte, 1500)
		for {
			n, peer, err := echo.ReadFrom(buf)
			if err != nil {
				return
			}
			_, _ = echo.WriteTo(buf[:n], peer)
		}
	}()
	for _, tc := range []struct {
		name   string
		limits NetworkLimits
		allow  bool
	}{
		{"open", NetworkLimits{}, true},
		{"disabled", NetworkLimits{Mode: 1}, false},
		{"allowlist", NetworkLimits{Mode: 2}, true},
		{"public-only", NetworkLimits{Mode: 3}, false},
		{"ingress", NetworkLimits{Ingress: 512}, true},
		{"egress", NetworkLimits{Egress: 512}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key, dir := guestLeaf(t, g, tc.name, KernelLimits{Network: tc.limits})
			cmd := guestCommand(t, dir, 24001, "/resource.test", "-test.run=^TestGuestDatagrams$")
			cmd.Env = append(cmd.Env, "RUNBOX_TEST_ECHO="+echo.LocalAddr().String())
			if tc.allow {
				cmd.Env = append(cmd.Env, "RUNBOX_TEST_EXPECT_ECHO=1")
			}
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("client: %v %s", err, out)
			}
			u := g.Usage(key)
			if u == nil || u.Network == nil {
				t.Fatal("missing network counters")
			}
			n := u.Network
			t.Logf("bytes in/out %d/%d, rejected %d/%d, throttled %d/%d", n.IngressBytes, n.EgressBytes, n.IngressDropped, n.EgressDropped, n.IngressThrottled, n.EgressThrottled)
			if tc.allow && (n.IngressBytes == 0 || n.EgressBytes == 0) {
				t.Fatal("expected allowed traffic")
			}
			if !tc.allow && (n.EgressDropped == 0 || n.EgressBytes != 0 || n.IngressBytes != 0) {
				t.Fatal("expected blocked traffic")
			}
			if (tc.limits.Ingress != 0) != (n.IngressThrottled > 0) || (tc.limits.Egress != 0) != (n.EgressThrottled > 0) {
				t.Fatal("unexpected directional throttle counters")
			}
			// With a 64 KiB initial bucket and an 8 second command deadline
			// a 512 B/s rule cannot admit more than 68 KiB in either direction.
			if tc.limits.Ingress > 0 && n.IngressBytes > 68<<10 || tc.limits.Egress > 0 && n.EgressBytes > 68<<10 {
				t.Fatal("burst exceeded the configured bucket and elapsed-time budget")
			}
			if tc.allow && (n.IngressThrottled != n.IngressDropped || n.EgressThrottled != n.EgressDropped) {
				t.Fatal("unexpected policy drops")
			}
			if err := g.Remove(key); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGuestDatagrams(t *testing.T) {
	target := os.Getenv("RUNBOX_TEST_ECHO")
	if !strings.HasPrefix(target, "192.0.2.1:") {
		t.Skip("launched by TestDelegatedNetwork")
	}
	if _, err := os.Stat("/runbox-test-guest"); err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("udp4", target, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var buf [1200]byte
	for i := range 128 {
		if i%8 == 0 {
			time.Sleep(4 * time.Millisecond)
		}
		if _, err := conn.Write(buf[:]); err != nil && !errors.Is(err, syscall.EPERM) && !errors.Is(err, syscall.ENOBUFS) {
			t.Fatal(err)
		}
	}
	if err := conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	n, err := conn.Read(buf[:])
	if os.Getenv("RUNBOX_TEST_EXPECT_ECHO") == "1" {
		if n != len(buf) || err != nil {
			t.Fatalf("echo: %d %v", n, err)
		}
	} else if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("expected blocked echo: %d %v", n, err)
	}
}
