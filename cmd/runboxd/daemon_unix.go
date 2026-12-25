//go:build !windows

package main

import "context"

func maybeRunAsPlatformService(_ func(context.Context) error) (bool, error) {
	return false, nil
}
