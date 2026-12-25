package admission

import "golang.org/x/sys/unix"

const volumeSupported = true

func readVolume(root string) Volume {
	var info unix.Statfs_t
	if unix.Statfs(root, &info) != nil || info.Bsize <= 0 {
		return Volume{}
	}
	block := uint64(info.Bsize)
	return Volume{Available: true, BytesFree: uint64(info.Bavail) * block, BytesTotal: uint64(info.Blocks) * block, InodesFree: uint64(info.Ffree), InodesTotal: uint64(info.Files)}
}
