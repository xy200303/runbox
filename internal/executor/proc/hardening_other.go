//go:build !linux

package proc

import (
	"log/slog"
	"os/exec"
)

func HardenContainerStartup(_, _ string, _ *slog.Logger) {}

type cgroupCounters struct {
	hasOOM  bool
	oomKill uint64
	hasPIDs bool
	pidsMax uint64
}

func readCgroupCounters() cgroupCounters { return cgroupCounters{} }

func wasKilledBySIGKILL(exitErr *exec.ExitError) bool {
	return exitErr != nil && exitErr.ExitCode() == 137
}
