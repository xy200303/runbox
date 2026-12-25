package admission

import (
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type Volume = sandbox.VolumeStatus

func (l Limits) checkVolume(v Volume) Volume {
	switch {
	case l.MinFreeBytes == 0 && l.MinFreeInodes == 0:
		return v
	case !v.Available:
		v.Reason = "volume_unavailable"
	case v.BytesFree < uint64(l.MinFreeBytes):
		v.Reason = "low_disk_space"
	case l.MinFreeInodes > 0 && v.InodesTotal == 0:
		v.Reason = "inode_stats_unavailable"
	case v.InodesFree < uint64(l.MinFreeInodes):
		v.Reason = "low_inodes"
	default:
		return v
	}
	v.AllocationBlocked = true
	return v
}

func (l Limits) Volume(root string) Volume { return l.checkVolume(readVolume(root)) }

// CheckAllocation runs only on a cold workspace creation, outside the admission
// mutex. Existing workspaces keep their cleanup and download paths available.
func (a *Admission) CheckAllocation(root string) error {
	l := a.Snapshot().Limits
	if l.MinFreeBytes == 0 && l.MinFreeInodes == 0 {
		return nil
	}
	v := l.Volume(root)
	if !v.AllocationBlocked {
		return nil
	}
	a.mu.Lock()
	a.state.AllocationRejected++
	a.mu.Unlock()
	return sandbox.NewError(503, v.Reason, "workspace allocation paused by resource gateway")
}
