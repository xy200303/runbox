package executor

import (
	"fmt"
	"log/slog"
	"runtime"
	"strconv"
	"strings"
)

var requiredCapabilities = []struct {
	bit  uint
	name string
}{
	{0, "CHOWN"},
	{1, "DAC_OVERRIDE"},
	{3, "FOWNER"},
	{5, "KILL"},
	{6, "SETGID"},
	{7, "SETUID"},
}

func requiredCapabilityNames() []string {
	names := make([]string, 0, len(requiredCapabilities))
	for _, capability := range requiredCapabilities {
		names = append(names, capability.name)
	}
	return names
}

// parseMissingCapabilities reads the effective capability mask from the
// CapEff line of /proc/self/status. Anything it cannot parse is treated as 0,
// which makes startup fail closed.
func parseMissingCapabilities(status string) []string {
	var effective uint64
	for _, line := range strings.Split(status, "\n") {
		if !strings.HasPrefix(line, "CapEff:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 2 {
			effective, _ = strconv.ParseUint(fields[1], 16, 64)
		}
		break
	}
	missing := make([]string, 0, len(requiredCapabilities))
	for _, capability := range requiredCapabilities {
		if effective&(1<<capability.bit) == 0 {
			missing = append(missing, capability.name)
		}
	}
	return missing
}

// CheckCapabilities enforces the startup policy before creating any workspace.
func CheckCapabilities(allowMissing bool, log *slog.Logger) error {
	if !CanDropPrivileges() {
		if runtime.GOOS == "linux" && !allowMissing {
			return fmt.Errorf("Linux requires per-identity UID switching; start with the required capabilities or opt into development mode with RUNBOX_ALLOW_MISSING_CAPS=1")
		}
		return nil
	}
	missing := missingCapabilities()
	if len(missing) == 0 {
		return nil
	}
	if !allowMissing {
		return fmt.Errorf("missing required Linux capabilities %v; add CHOWN, FOWNER, SETUID, SETGID, DAC_OVERRIDE and KILL to the container, or set RUNBOX_ALLOW_MISSING_CAPS=1 for development", missing)
	}
	log.Warn("missing Linux capabilities; workspace ownership or timeout kills may fail",
		"missing", missing,
		"hint", "add CHOWN, FOWNER, SETUID, SETGID, DAC_OVERRIDE and KILL to the container",
	)
	return nil
}
