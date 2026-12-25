//go:build linux

package platform

import "github.com/xy200303/runbox/internal/cli/platform/linux"

var currentAdapter Adapter = linux.New()
