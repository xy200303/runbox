//go:build !linux

package resource

import "os"

const volumeSupported = false

func readVolume(root string) Volume {
	if root == "" {
		return Volume{}
	}
	info, err := os.Stat(root)
	return Volume{Available: err == nil && info.IsDir()}
}
