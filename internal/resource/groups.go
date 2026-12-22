package resource

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/xy200303/runbox/sdk/go"
)

// Groups operates only below an explicitly delegated, service-owned root.
// A leaf is shared by every process of the identity, even without a current
// hard limit. Subsequent policy changes therefore also cover idle helpers.
type Groups struct {
	network networkController
	root    string
	leaves  sync.Map
}

type leaf struct {
	networkID uint64
	mu        sync.Mutex
	applied   KernelLimits
	ready     bool
}

func OpenGroups(root string) (*Groups, error) {
	if root == "" {
		return &Groups{}, nil
	}
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return nil, errors.New("RUNBOX_CGROUP_ROOT must be an absolute dedicated subtree")
	}
	if err := probeGroup(root); err != nil {
		return nil, err
	}
	return &Groups{root: root}, nil
}

func (g *Groups) Enabled() bool { return g != nil && g.root != "" }

func (g *Groups) path(key string) string { return filepath.Join(g.root, "runbox-"+key) }

func (g *Groups) Prepare(key string, k KernelLimits) (string, error) {
	if !g.Enabled() {
		if k.Required() {
			return "", sandbox.NewError(503, "missing_capability", "delegated cgroup v2 unavailable")
		}
		return "", nil
	}
	if k.Network.Required() && g.network == nil {
		return "", sandbox.NewError(503, "missing_capability", "network policy unavailable")
	}
	if !sandbox.ValidKey(key) {
		return "", sandbox.BadRequest("invalid identity hash")
	}
	dir := g.path(key)
	value, ok := g.leaves.Load(key)
	if !ok {
		value, _ = g.leaves.LoadOrStore(key, &leaf{})
	}
	l := value.(*leaf)
	// Only the infrequent configuration step is protected. A permit, execution
	// or file operation never holds this mutex.
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ready && l.applied == k {
		return dir, nil
	}
	l.ready = false
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", groupError()
	}
	if err := setLimits(dir, k); err != nil {
		return "", groupError()
	}
	if g.network != nil {
		networkID, err := g.network.Set(dir, k.Network)
		if err != nil {
			return "", groupError()
		}
		l.networkID = networkID
	}
	l.applied = k
	l.ready = true
	return dir, nil
}

func groupError() error {
	return sandbox.NewError(503, "resource_unavailable", "cannot apply identity resource limits")
}

func (g *Groups) Usage(key string) *sandbox.ContainerUsage {
	if !g.Enabled() || !sandbox.ValidKey(key) {
		return nil
	}
	usage := readContainer(g.path(key))
	if v, ok := g.leaves.Load(key); ok && usage != nil && g.network != nil {
		l := v.(*leaf)
		l.mu.Lock()
		id := l.networkID
		l.mu.Unlock()
		usage.Network = g.network.Usage(id)
	}
	return usage
}

// Remove is called only after the workspace is reserved for removal and all
// owned processes have exited. A populated group cannot be removed.
func (g *Groups) Remove(key string) error {
	if !g.Enabled() {
		return nil
	}
	if !sandbox.ValidKey(key) {
		return groupError()
	}
	if err := os.Remove(g.path(key)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return groupError()
	}
	if v, ok := g.leaves.LoadAndDelete(key); ok && g.network != nil {
		g.network.Remove(v.(*leaf).networkID)
	}
	return nil
}

func (g *Groups) Close() {
	if !g.Enabled() {
		return
	}
	g.leaves.Range(func(k, _ any) bool { _ = g.Remove(k.(string)); return true })
	if g.network != nil {
		g.network.Close()
	}
}

func controlValues(k KernelLimits) map[string]string {
	maximum := func(n int64) string {
		if n == 0 {
			return "max"
		}
		return strconv.FormatInt(n, 10)
	}
	weight := k.CPUWeight
	if weight == 0 {
		weight = 100
	}
	swap := "max"
	if k.SwapLimited {
		swap = strconv.FormatInt(k.SwapMax, 10)
	}
	return map[string]string{
		"memory.high":     maximum(k.MemoryHigh),
		"memory.max":      maximum(k.MemoryMax),
		"memory.swap.max": swap,
		"cpu.max":         maximum(k.CPUMillis*100) + " 100000",
		"cpu.weight":      strconv.FormatInt(weight, 10),
		"pids.max":        maximum(k.PIDs),
	}
}
