//go:build !linux

package admission

import "github.com/shirou/gopsutil/v4/disk"

const volumeSupported = false

func readVolume(root string) Volume {
	if root == "" {
		return Volume{}
	}
	v, err := disk.Usage(root)
	if err != nil || v.Total == 0 {
		return Volume{}
	}
	return Volume{Available: true, BytesTotal: v.Total, BytesFree: v.Free, InodesTotal: v.InodesTotal, InodesFree: v.InodesFree}
}
