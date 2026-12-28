package proc

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCommandEnvDoesNotLeakServerSecrets(t *testing.T) {
	t.Setenv("RUNBOX_TOKEN", "super-secret")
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
	spec := Spec{PipIndex: "https://pypi.example/simple", NpmRegistry: "https://npm.example"}
	env := commandEnv(t.TempDir(), spec.mirrorEnv())
	if !slices.Contains(env, "UV_DEFAULT_INDEX="+spec.PipIndex) {
		t.Fatal("uv must use the configured Python index")
	}
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "PIP_INDEX_URL=https://pypi.example/simple") {
		t.Fatalf("pip index missing from command env:\n%s", joined)
	}
	if !strings.Contains(joined, "NPM_CONFIG_REGISTRY=https://npm.example") {
		t.Fatalf("npm registry missing from command env:\n%s", joined)
	}
	if strings.Contains(joined, "RUNBOX_TOKEN") {
		t.Fatal("runner secrets must never reach commands")
	}
}

func TestCommandEnvWorkspaceTools(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "项目 tools")
	for _, name := range []string{"PIXI_HOME", "PNPM_HOME", "UV_TOOL_BIN_DIR", "MISE_DATA_DIR", "XDG_DATA_HOME"} {
		t.Setenv(name, "host-only")
	}
	env := commandEnv(dir, nil)
	for _, entry := range env {
		if strings.Contains(entry, "host-only") {
			t.Fatalf("inherited a host tool directory: %s", entry)
		}
	}
	for key, subdir := range map[string]string{
		"HOME": ".", "PIXI_HOME": ".pixi", "PNPM_HOME": ".local/share/pnpm",
		"UV_TOOL_BIN_DIR": ".local/bin", "XDG_DATA_HOME": ".local/share", "XDG_STATE_HOME": ".local/state",
	} {
		want := key + "=" + filepath.Join(dir, subdir)
		if !slices.Contains(env, want) {
			t.Errorf("missing %s", want)
		}
	}
	var path string
	for _, entry := range env {
		if strings.HasPrefix(entry, "PATH=") {
			path = strings.TrimPrefix(entry, "PATH=")
		}
	}
	dirs := strings.Split(path, string(os.PathListSeparator))
	for _, subdir := range []string{".local/bin", ".npm-global/bin", ".local/share/pnpm", ".pixi/bin", ".local/share/mise/shims"} {
		if !slices.Contains(dirs, filepath.Join(dir, subdir)) {
			t.Errorf("workspace %s missing from PATH", subdir)
		}
	}
}
