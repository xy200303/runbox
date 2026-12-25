package executor

import (
	"os"
	"runtime"
	"strings"
)

// gVisorSentrySignature is the synthetic /proc/version banner emitted by the
// gVisor Sentry user-space kernel.
const gVisorSentrySignature = "Linux version 4.4.0 #1 SMP Sun Jan 10 15:06:54 PST 2016"

// IsGVisor reports whether the current process is running inside a gVisor
// (runsc) sandbox where host eBPF and delegated cgroup v2 operations are
// unavailable.
func IsGVisor() bool {
	if isGVisorEnv(os.Getenv) {
		return true
	}
	if runtime.GOOS != "linux" {
		return false
	}
	data, err := os.ReadFile("/proc/version")
	if err != nil {
		return false
	}
	return isGVisorProcVersion(string(data))
}

func isGVisorEnv(getenv func(string) string) bool {
	if getenv == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(getenv("RUNBOX_RUNTIME")), "runsc") {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(getenv("RUNBOX_GVISOR"))) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

func isGVisorProcVersion(content string) bool {
	trimmed := strings.TrimSpace(content)
	return strings.HasPrefix(trimmed, gVisorSentrySignature)
}
