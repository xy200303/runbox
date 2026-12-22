//go:build linux

package resource

import (
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xy200303/runbox/sdk/go"
)

func TestDelegatedIdentityGroup(t *testing.T) {
	root := os.Getenv("RUNBOX_TEST_CGROUP_ROOT")
	if root == "" {
		t.Skip("requires a pre-delegated test cgroup v2 root")
	}
	g, err := OpenGroups(root)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	key, err := sandbox.NewIdentity(rand.Text()).CanonicalKey()
	if err != nil {
		t.Fatal(err)
	}
	k := KernelLimits{MemoryMax: 64 << 20, MemoryHigh: 48 << 20, CPUMillis: 500, CPUWeight: 150, PIDs: 64, SwapLimited: true}
	dir, err := g.Prepare(key, k)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range controlValues(k) {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || strings.TrimSpace(string(raw)) != want {
			t.Fatalf("%s got %q, want %s: %v", name, raw, want, err)
		}
	}
	cmd := exec.Command("/bin/cat", "/proc/self/cgroup")
	done, err := BindGroup(cmd, dir)
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.Output()
	done()
	if err != nil || !strings.HasSuffix(strings.TrimSpace(string(out)), "/runbox-"+key) {
		t.Fatalf("process outside its group: %q, %v", out, err)
	}
	if g.Usage(key) == nil {
		t.Fatal("missing identity group usage")
	}
	if err := g.Remove(key); err != nil {
		t.Fatal(err)
	}
}
