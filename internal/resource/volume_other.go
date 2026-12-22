//go:build !linux

package resource

const volumeSupported = false

func readVolume(string) Volume { return Volume{} }
