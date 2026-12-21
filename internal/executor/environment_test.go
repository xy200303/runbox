package executor

import (
	"strings"
	"testing"
)

func TestCommandEnvDoesNotLeakServerSecrets(t *testing.T) {
	t.Setenv("RUNBOX_API_KEY", "super-secret")
	t.Setenv("DATABASE_URL", "postgres://secret")
	env := commandEnv(t.TempDir(), nil)
	for _, entry := range env {
		if strings.Contains(entry, "super-secret") || strings.Contains(entry, "postgres://secret") {
			t.Fatalf("server secret leaked into command environment: %s", entry)
		}
		if strings.HasPrefix(entry, "RUNBOX_") {
			t.Fatalf("runner configuration leaked into command environment: %s", entry)
		}
	}
}
func TestCommandEnvInjectsConfiguredMirrors(t *testing.T) {
	env := commandEnv("/workspace/ws", []string{
		"PIP_INDEX_URL=https://pypi.example/simple",
		"NPM_CONFIG_REGISTRY=https://npm.example",
	})
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "PIP_INDEX_URL=https://pypi.example/simple") {
		t.Fatalf("pip index missing from command env:\n%s", joined)
	}
	if !strings.Contains(joined, "NPM_CONFIG_REGISTRY=https://npm.example") {
		t.Fatalf("npm registry missing from command env:\n%s", joined)
	}
	if strings.Contains(joined, "RUNBOX_API_KEY") {
		t.Fatal("runner secrets must never reach commands")
	}
}
