package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func env(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestReadServiceSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "系统配置.env")
	t.Setenv("RUNBOX_SHUTDOWN_TIMEOUT", "")
	t.Setenv("RUNBOX_ADDR", ":38099")
	if _, err := ReadEnvFile(path); !os.IsNotExist(err) {
		t.Fatalf("missing settings file: %v", err)
	}
	data := "\uFEFFexport RUNBOX_SHUTDOWN_TIMEOUT=\"75s\"\r\n# comment\r\nRUNBOX_ADDR=':8099'\r\n"
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	settings, err := ReadEnvFile(path)
	if err != nil || settings["RUNBOX_SHUTDOWN_TIMEOUT"] != "75s" || settings["RUNBOX_ADDR"] != ":8099" {
		t.Fatalf("read settings: %v, %v", settings, err)
	}
	if os.Getenv("RUNBOX_SHUTDOWN_TIMEOUT") != "" || os.Getenv("RUNBOX_ADDR") != ":38099" {
		t.Fatal("reading settings changed the calling process")
	}
	if err := LoadEnvFileIntoProcess(path); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("RUNBOX_SHUTDOWN_TIMEOUT") != "75s" || os.Getenv("RUNBOX_ADDR") != ":38099" {
		t.Fatal("daemon must load unset settings and preserve existing overrides")
	}
}

func TestDefaults(t *testing.T) {
	cfg, err := FromEnv(env(map[string]string{"RUNBOX_TOKEN": "secret"}))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Addr != ":8099" || cfg.Root != ".runbox" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.MaxConcurrency != 0 || cfg.MaxUploadBytes != 20<<20 {
		t.Fatalf("unexpected limits: %+v", cfg)
	}
	if cfg.MaxCommandBytes != 64<<10 || cfg.MaxAttachments != 64 {
		t.Fatalf("unexpected command/input limits: %+v", cfg)
	}
	if cfg.AllowMissingCapabilities {
		t.Fatal("missing capabilities must fail closed by default")
	}
	if cfg.Retention != 7*24*time.Hour || cfg.DefaultTimeout != 60*time.Second || cfg.MaxTimeout != 300*time.Second {
		t.Fatalf("unexpected durations: %+v", cfg)
	}
}

func TestTokenRequired(t *testing.T) {
	if _, err := FromEnv(env(nil)); err == nil || !strings.Contains(err.Error(), "RUNBOX_TOKEN") {
		t.Fatalf("expected token error, got %v", err)
	}
	cfg, err := FromEnv(env(map[string]string{"RUNBOX_ALLOW_ANONYMOUS": "1"}))
	if err != nil {
		t.Fatalf("anonymous load: %v", err)
	}
	if !cfg.AllowAnonymous {
		t.Fatal("anonymous flag not set")
	}
}

func TestForeignEnvIsIgnored(t *testing.T) {
	cfg, err := FromEnv(env(map[string]string{
		"RUNBOX_TOKEN":           "real-key",
		"RUNBOX_MAX_CONCURRENCY": "4",
		"SANDBOX_RUNNER_ADDR":    ":9999",
		"SANDBOX_RUNNER_KEY":     "foreign-key",
		"AGENT_SANDBOX_ROOT":     "/data",
	}))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Addr != ":8099" || cfg.Root != ".runbox" || cfg.Token != "real-key" || cfg.MaxConcurrency != 4 {
		t.Fatalf("foreign environment was not ignored: %+v", cfg)
	}
	if _, err := FromEnv(env(map[string]string{"SANDBOX_RUNNER_KEY": "foreign-key"})); err == nil {
		t.Fatal("a foreign token must not satisfy RUNBOX_TOKEN")
	}
}

func TestOverrides(t *testing.T) {
	cfg, err := FromEnv(env(map[string]string{
		"RUNBOX_TOKEN":              "k",
		"RUNBOX_MAX_UPLOAD_BYTES":   "1MiB",
		"RUNBOX_MAX_COMMAND_BYTES":  "1KiB",
		"RUNBOX_MAX_ATTACHMENTS":    "8",
		"RUNBOX_RETENTION":          "3d",
		"RUNBOX_MAX_TIMEOUT":        "10m",
		"RUNBOX_DEFAULT_TIMEOUT":    "30s",
		"RUNBOX_UID_MIN":            "1000",
		"RUNBOX_UID_MAX":            "1100",
		"RUNBOX_LOG_FORMAT":         "json",
		"RUNBOX_ALLOW_MISSING_CAPS": "1",
		"RUNBOX_PIP_INDEX":          "https://pypi.example/simple",
		"RUNBOX_NPM_REGISTRY":       "https://npm.example",
	}))
	if err != nil {
		t.Fatalf("load overrides: %v", err)
	}
	if cfg.MaxUploadBytes != 1<<20 {
		t.Fatalf("unexpected sizes: %+v", cfg)
	}
	if cfg.MaxCommandBytes != 1<<10 || cfg.MaxAttachments != 8 {
		t.Fatalf("unexpected command/input limits: %+v", cfg)
	}
	if cfg.Retention != 72*time.Hour || cfg.MaxTimeout != 10*time.Minute {
		t.Fatalf("unexpected durations: %+v", cfg)
	}
	if cfg.LogFormat != "json" {
		t.Fatalf("unexpected log format: %s", cfg.LogFormat)
	}
	if !cfg.AllowMissingCapabilities {
		t.Fatal("RUNBOX_ALLOW_MISSING_CAPS was not applied")
	}
	if cfg.PipIndex != "https://pypi.example/simple" || cfg.NpmRegistry != "https://npm.example" {
		t.Fatalf("unexpected package mirrors: %+v", cfg)
	}
}

func TestInvalidCombinations(t *testing.T) {
	cases := map[string]map[string]string{
		"small timeout": {
			"RUNBOX_TOKEN": "k", "RUNBOX_DEFAULT_TIMEOUT": "10m", "RUNBOX_MAX_TIMEOUT": "1m",
		},
		"bad pip mirror": {
			"RUNBOX_TOKEN": "k", "RUNBOX_PIP_INDEX": "pypi.example",
		},
		"bad uid range": {
			"RUNBOX_TOKEN": "k", "RUNBOX_UID_MIN": "200", "RUNBOX_UID_MAX": "100",
		},
		"uid zero": {
			"RUNBOX_TOKEN": "k", "RUNBOX_UID_MIN": "0", "RUNBOX_UID_MAX": "100",
		},
		"tls pair": {
			"RUNBOX_TOKEN": "k", "RUNBOX_TLS_CERT": "/tmp/cert",
		},
		"log format": {
			"RUNBOX_TOKEN": "k", "RUNBOX_LOG_FORMAT": "xml",
		},
		"request smaller than upload": {
			"RUNBOX_TOKEN": "k", "RUNBOX_MAX_UPLOAD_BYTES": "20MB", "RUNBOX_MAX_REQUEST_BYTES": "1MB",
		},
		"allow missing caps": {
			"RUNBOX_TOKEN": "k", "RUNBOX_ALLOW_MISSING_CAPS": "maybe",
		},
		"zero inputs": {
			"RUNBOX_TOKEN": "k", "RUNBOX_MAX_ATTACHMENTS": "0",
		},
	}
	for name, values := range cases {
		if _, err := FromEnv(env(values)); err == nil {
			t.Fatalf("%s: expected validation error", name)
		}
	}
}

func TestParseBytes(t *testing.T) {
	valid := map[string]int64{
		"1024": 1024,
		"1B":   1,
		"1K":   1024,
		"1KiB": 1024,
		"1KB":  1000,
		"20MB": 20 * 1000 * 1000,
		"2MiB": 2 << 20,
		"1GiB": 1 << 30,
	}
	for input, want := range valid {
		got, err := ParseBytes(input)
		if err != nil || got != want {
			t.Fatalf("ParseBytes(%q)=%d,%v want %d", input, got, err, want)
		}
	}
	for _, input := range []string{"", "abc", "-1", "1.5GB"} {
		if _, err := ParseBytes(input); err == nil {
			t.Fatalf("expected error for %q", input)
		}
	}
}

func TestParseDuration(t *testing.T) {
	valid := map[string]time.Duration{
		"30":  30 * time.Second,
		"90s": 90 * time.Second,
		"2h":  2 * time.Hour,
		"7d":  7 * 24 * time.Hour,
	}
	for input, want := range valid {
		got, err := ParseDuration(input)
		if err != nil || got != want {
			t.Fatalf("ParseDuration(%q)=%v,%v want %v", input, got, err, want)
		}
	}
	if _, err := ParseDuration("soon"); err == nil {
		t.Fatal("expected error")
	}
}

func TestTokenSources(t *testing.T) {
	p := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(p, []byte("test-secret\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := FromEnv(env(map[string]string{"RUNBOX_TOKEN_FILE": p}))
	if err != nil || cfg.Token != "test-secret" {
		t.Fatalf("token file: %v", err)
	}
	for _, values := range []map[string]string{
		{"RUNBOX_API_KEY": "legacy"},
		{"RUNBOX_TOKEN": "abc def"},
		{"RUNBOX_TOKEN": "abc", "RUNBOX_TOKEN_FILE": p},
		{"RUNBOX_TOKEN_FILE": p + ".missing"},
	} {
		if _, err := FromEnv(env(values)); err == nil {
			t.Fatal("invalid token configuration accepted")
		}
	}
}

func TestAdminUIFlagUpgrade(t *testing.T) {
	input := map[string]string{"RUNBOX_TOKEN": "test", "RUNBOX_ADMIN_ENABLED": "true", "RUNBOX_CONSOLE_ENABLED": "false"}
	cfg, err := FromEnv(env(input))
	if err != nil || cfg.AdminUIEnabled {
		t.Fatalf("previous opt-out must keep the Admin UI disabled: %v", err)
	}
	input["RUNBOX_ADMIN_UI_ENABLED"] = "true"
	cfg, err = FromEnv(env(input))
	if err != nil || !cfg.AdminUIEnabled {
		t.Fatalf("explicit Admin UI flag must take precedence: %v", err)
	}
}

func TestManagementBootstrap(t *testing.T) {
	input := map[string]string{"RUNBOX_TOKEN": "test", "RUNBOX_ADMIN_UI_ENABLED": "false"}
	cfg, err := FromEnv(env(input))
	if err != nil || !cfg.AdminEnabled || cfg.AdminUIEnabled || cfg.AdminAddr != "" {
		t.Fatalf("expected single-port admin enabled by default: %+v err=%v", cfg, err)
	}
	input["RUNBOX_ADMIN_ADDR"] = "127.0.0.1:8100"
	cfg, err = FromEnv(env(input))
	if err != nil || cfg.AdminAddr != "127.0.0.1:8100" {
		t.Fatalf("expected optional separate admin addr accepted: %+v err=%v", cfg, err)
	}
	input["RUNBOX_ADMIN_ADDR"] = ":8099"
	if _, err := FromEnv(env(input)); err == nil {
		t.Fatal("allowed duplicate separate listener address")
	}
}

func TestStorageCombinations(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		for _, cache := range []string{"memory", "redis"} {
			values := map[string]string{"RUNBOX_TOKEN": "dev", "RUNBOX_DB_DRIVER": driver, "RUNBOX_CACHE_DRIVER": cache}
			if driver == "postgres" {
				values["RUNBOX_DB_DSN"] = "postgres://localhost/test"
			}
			if cache == "redis" {
				values["RUNBOX_REDIS_URL"] = "redis://localhost:6379/0"
			}
			if _, err := FromEnv(env(values)); err != nil {
				t.Fatalf("%s %s: %v", driver, cache, err)
			}
		}
	}
	for _, values := range []map[string]string{
		{"RUNBOX_DB_DRIVER": "typo"}, {"RUNBOX_CACHE_DRIVER": "typo"}, {"RUNBOX_DB_DRIVER": "postgres"},
		{"RUNBOX_DB_DSN": "secret"}, {"RUNBOX_REDIS_URL": "redis://localhost"},
		{"RUNBOX_CACHE_DRIVER": "redis", "RUNBOX_REDIS_URL": "http://secret"},
	} {
		values["RUNBOX_TOKEN"] = "dev"
		if _, err := FromEnv(env(values)); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("invalid storage config or credential disclosure")
		}
	}
}
