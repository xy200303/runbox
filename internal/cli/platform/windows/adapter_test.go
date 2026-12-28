//go:build windows

package windows

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/shared/config"
)

func TestServiceStopTimeout(t *testing.T) {
	env := filepath.Join(t.TempDir(), "配置 & settings.env")
	t.Setenv("RUNBOX_SHUTDOWN_TIMEOUT", "")
	base := config.Defaults().ShutdownTimeout
	if got := serviceStopTimeout(env); got <= base {
		t.Fatalf("stop budget %s must exceed HTTP drain %s", got, base)
	}
	for _, value := range []string{"75s", "75"} {
		if err := os.WriteFile(env, []byte("RUNBOX_SHUTDOWN_TIMEOUT="+value+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if got := serviceStopTimeout(env); got <= 75*time.Second {
			t.Fatalf("stop budget %s ignored %s", got, value)
		}
	}
	t.Setenv("RUNBOX_SHUTDOWN_TIMEOUT", "2m")
	if got := serviceStopTimeout(env); got <= 2*time.Minute {
		t.Fatalf("ignored service environment: %s", got)
	}
}
