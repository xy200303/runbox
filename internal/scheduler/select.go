// Package scheduler selects an eligible node only for new identities.
package scheduler

import (
	"math"
	"slices"

	"github.com/xy200303/runbox/sdk/go"
)

// Choose minimizes assigned work relative to capacity. A placement remains
// durable if load changes or the worker later becomes unavailable.
func Choose(nodes []sandbox.NodeStatus, required []string) (sandbox.NodeStatus, bool) {
	var best sandbox.NodeStatus
	score := math.Inf(1)
	for _, n := range nodes {
		if n.Status != "ready" || n.Volume == nil || !n.Volume.Available || n.Volume.AllocationBlocked {
			continue
		}
		if slices.ContainsFunc(required, func(tool string) bool { return !n.Features[tool] }) {
			continue
		}
		cost := 1 + float64(n.Assignments) + float64(n.Running+n.Queued)
		if n.Volume.BytesTotal > 0 {
			if n.Volume.BytesFree == 0 {
				continue
			}
			cost *= float64(n.Volume.BytesTotal) / float64(n.Volume.BytesFree)
		}
		if n.Volume.InodesTotal > 0 && n.Volume.InodesFree == 0 {
			continue
		}
		if h := n.Container; h != nil {
			if h.CPUCores != nil && *h.CPUCores > 0 {
				cost /= *h.CPUCores
			}
			if h.MemoryBytes != nil && h.MemoryLimit != nil {
				if *h.MemoryBytes >= *h.MemoryLimit {
					continue
				}
				cost *= float64(*h.MemoryLimit) / float64(*h.MemoryLimit-*h.MemoryBytes)
			}
			if h.PIDs != nil && h.PIDLimit != nil && *h.PIDs >= *h.PIDLimit {
				continue
			}
		}
		if n.Applied != nil && n.Applied.MaxConcurrency > 0 {
			if n.Running >= n.Applied.MaxConcurrency {
				continue
			}
			cost *= float64(n.Applied.MaxConcurrency) / float64(n.Applied.MaxConcurrency-n.Running)
		}
		if cost < score {
			score = cost
			best = n
		}
	}
	return best, best.ID != ""
}
