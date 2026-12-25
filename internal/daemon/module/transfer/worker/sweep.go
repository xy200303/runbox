// Package worker periodically sweeps expired idle workspaces on the host.
package worker

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	"github.com/xy200303/runbox/internal/shared/admission"
)

func RunSweepLoop(
	ctx context.Context,
	host contract.WorkspaceHost,
	gateway *admission.Admission,
	defaultInterval time.Duration,
	isNodeReady func() bool,
	logger *slog.Logger,
) {
	current := func() time.Duration {
		if gateway != nil {
			if seconds := gateway.Snapshot().SweepIntervalSeconds; seconds > 0 {
				return time.Duration(seconds) * time.Second
			}
		}
		return defaultInterval
	}
	ticker := time.NewTicker(current())
	defer ticker.Stop()

	var changed <-chan struct{}
	if gateway != nil {
		changed = gateway.ScheduleChanged()
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-changed:
			ticker.Reset(current())
		case <-ticker.C:
			if isNodeReady != nil && !isNodeReady() {
				continue
			}
			swept, err := host.Sweep(ctx)
			if err != nil && !errors.Is(err, context.Canceled) {
				if logger != nil {
					logger.Warn("workspace sweep failed", "error", err)
				}
				continue
			}
			if swept > 0 && logger != nil {
				logger.Info("workspace sweep finished", "removed", swept)
			}
		}
	}
}
