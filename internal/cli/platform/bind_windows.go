//go:build windows

package platform

import "github.com/xy200303/runbox/internal/cli/platform/windows"

var currentAdapter Adapter = windows.New()
