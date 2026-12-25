//go:build darwin

package platform

import "github.com/xy200303/runbox/internal/cli/platform/darwin"

var currentAdapter Adapter = darwin.New()
