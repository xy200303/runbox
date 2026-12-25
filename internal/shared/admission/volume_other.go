//go:build !linux

package admission

import "os"

const volumeSupported = false

func readVolume(root string) Volume {
	if root == "" {
		return Volume{}
	}
	info, err := os.Stat(root)
	return Volume{Available: err == nil && info.IsDir()}
}
