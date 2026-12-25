package admission

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// Container reports the current process's cgroup v2, never a guessed host
// ceiling. Values unavailable on the current platform stay absent.
func Container() *sandbox.ContainerUsage {
	paths, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return nil
	}
	for _, line := range strings.Split(string(paths), "\n") {
		rel, ok := strings.CutPrefix(line, "0::/")
		if !ok || (rel != "" && !filepath.IsLocal(rel)) {
			continue
		}
		return readContainer(filepath.Join("/sys/fs/cgroup", rel))
	}
	return nil
}

func readContainer(dir string) *sandbox.ContainerUsage {
	fields := func(file string) []string {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			return nil
		}
		return strings.Fields(string(data))
	}
	number := func(s string) *uint64 {
		n, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return nil
		}
		return &n
	}
	single := func(file string) *uint64 {
		row := fields(file)
		if len(row) != 1 {
			return nil
		}
		return number(row[0])
	}
	metric := func(row []string, key string) *uint64 {
		for i := 0; i+1 < len(row); i += 2 {
			if row[i] == key {
				return number(row[i+1])
			}
		}
		return nil
	}
	cpu := fields("cpu.stat")
	memory := fields("memory.events")
	usage := &sandbox.ContainerUsage{
		MemoryBytes: single("memory.current"), MemoryLimit: single("memory.max"), MemoryPeak: single("memory.peak"),
		OOMKills:         metric(memory, "oom_kill"),
		PIDLimitEvents:   metric(fields("pids.events"), "max"),
		MemoryHighEvents: metric(memory, "high"), MemoryMaxEvents: metric(memory, "max"),
		PIDs: single("pids.current"), PIDLimit: single("pids.max"),
		CPUUsageUS: metric(cpu, "usage_usec"), CPUThrottledUS: metric(cpu, "throttled_usec"),
	}
	if max := fields("cpu.max"); len(max) == 2 {
		quota, period := number(max[0]), number(max[1])
		if quota != nil && period != nil && *period != 0 {
			cores := float64(*quota) / float64(*period)
			usage.CPUCores = &cores
		}
	}
	if usage.MemoryBytes == nil && usage.PIDs == nil && usage.CPUUsageUS == nil {
		return nil
	}
	return usage
}

// Accumulate is called once for each authorized, active identity. Limits and
// peaks are not additive. A missing observation must not look like a zero.
func Accumulate(total *sandbox.NamespaceUsage, u *sandbox.ContainerUsage) {
	total.Active++
	if u == nil {
		return
	}
	total.Sampled++
	add := func(dst **uint64, value *uint64) {
		if value == nil {
			return
		}
		if *dst == nil {
			*dst = new(uint64)
		}
		**dst += *value
	}
	add(&total.MemoryBytes, u.MemoryBytes)
	add(&total.CPUUsageUS, u.CPUUsageUS)
	add(&total.PIDs, u.PIDs)
	if u.Network != nil {
		total.NetworkSampled++
		add(&total.IngressBytes, &u.Network.IngressBytes)
		add(&total.EgressBytes, &u.Network.EgressBytes)
	}
}
