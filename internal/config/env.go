package config

import (
	"fmt"
	"os"
	"strings"
)

// Load reads configuration from the process environment.
func Load() (Config, error) { return FromEnv(os.Getenv) }

// FromEnv reads configuration through get, which makes the loader testable.
// Only RUNBOX_* names are read; there are no compatibility aliases.
func FromEnv(get func(string) string) (Config, error) {
	cfg := Defaults()
	cfg.Addr = stringOr(get("RUNBOX_ADDR"), cfg.Addr)
	cfg.APIKey = strings.TrimSpace(get("RUNBOX_API_KEY"))
	cfg.Root = stringOr(get("RUNBOX_ROOT"), cfg.Root)

	boolValue, err := parseBool(get("RUNBOX_ALLOW_ANONYMOUS"), false)
	if err != nil {
		return Config{}, fmt.Errorf("RUNBOX_ALLOW_ANONYMOUS: %w", err)
	}
	cfg.AllowAnonymous = boolValue

	allowMissing, err := parseBool(get("RUNBOX_ALLOW_MISSING_CAPS"), false)
	if err != nil {
		return Config{}, fmt.Errorf("RUNBOX_ALLOW_MISSING_CAPS: %w", err)
	}
	cfg.AllowMissingCapabilities = allowMissing

	if value := get("RUNBOX_MAX_REQUEST_BYTES"); value != "" {
		if cfg.MaxRequestBytes, err = ParseBytes(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_MAX_REQUEST_BYTES: %w", err)
		}
	}
	if value := get("RUNBOX_MAX_UPLOAD_BYTES"); value != "" {
		if cfg.MaxUploadBytes, err = ParseBytes(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_MAX_UPLOAD_BYTES: %w", err)
		}
	}
	if value := get("RUNBOX_MAX_COMMAND_BYTES"); value != "" {
		if cfg.MaxCommandBytes, err = ParseBytes(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_MAX_COMMAND_BYTES: %w", err)
		}
	}
	if value := get("RUNBOX_MAX_ATTACHMENTS"); value != "" {
		if cfg.MaxAttachments, err = parseInt(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_MAX_ATTACHMENTS: %w", err)
		}
	}
	if value := get("RUNBOX_MAX_STDOUT_BYTES"); value != "" {
		if cfg.MaxStdoutBytes, err = parseInt(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_MAX_STDOUT_BYTES: %w", err)
		}
	}
	if value := get("RUNBOX_MAX_OUTPUT_FILES"); value != "" {
		if cfg.MaxOutputFiles, err = parseInt(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_MAX_OUTPUT_FILES: %w", err)
		}
	}
	if value := get("RUNBOX_MAX_OUTPUT_BYTES"); value != "" {
		if cfg.MaxOutputBytes, err = ParseBytes(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_MAX_OUTPUT_BYTES: %w", err)
		}
	}
	if value := get("RUNBOX_MAX_BATCH_FILES"); value != "" {
		if cfg.MaxBatchFiles, err = parseInt(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_MAX_BATCH_FILES: %w", err)
		}
	}
	if value := get("RUNBOX_MAX_BATCH_BYTES"); value != "" {
		if cfg.MaxBatchBytes, err = ParseBytes(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_MAX_BATCH_BYTES: %w", err)
		}
	}
	if value := get("RUNBOX_QUOTA_BYTES"); value != "" {
		if cfg.QuotaBytes, err = ParseBytes(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_QUOTA_BYTES: %w", err)
		}
	}
	if value := get("RUNBOX_RETENTION"); value != "" {
		if cfg.Retention, err = ParseDuration(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_RETENTION: %w", err)
		}
	}
	if value := get("RUNBOX_SWEEP_INTERVAL"); value != "" {
		if cfg.SweepInterval, err = ParseDuration(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_SWEEP_INTERVAL: %w", err)
		}
	}
	if value := get("RUNBOX_MAX_CONCURRENCY"); value != "" {
		if cfg.MaxConcurrency, err = parseInt(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_MAX_CONCURRENCY: %w", err)
		}
	}
	if value := get("RUNBOX_PIP_INDEX"); value != "" {
		if cfg.PipIndex = strings.TrimSpace(value); cfg.PipIndex != "" && !strings.HasPrefix(cfg.PipIndex, "http") {
			return Config{}, fmt.Errorf("RUNBOX_PIP_INDEX must be an http(s) URL")
		}
	}
	if value := get("RUNBOX_NPM_REGISTRY"); value != "" {
		if cfg.NpmRegistry = strings.TrimSpace(value); cfg.NpmRegistry != "" && !strings.HasPrefix(cfg.NpmRegistry, "http") {
			return Config{}, fmt.Errorf("RUNBOX_NPM_REGISTRY must be an http(s) URL")
		}
	}
	if value := get("RUNBOX_UID_MIN"); value != "" {
		if cfg.UIDMin, err = parseInt(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_UID_MIN: %w", err)
		}
	}
	if value := get("RUNBOX_UID_MAX"); value != "" {
		if cfg.UIDMax, err = parseInt(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_UID_MAX: %w", err)
		}
	}
	if value := get("RUNBOX_DEFAULT_TIMEOUT"); value != "" {
		if cfg.DefaultTimeout, err = ParseDuration(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_DEFAULT_TIMEOUT: %w", err)
		}
	}
	if value := get("RUNBOX_MAX_TIMEOUT"); value != "" {
		if cfg.MaxTimeout, err = ParseDuration(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_MAX_TIMEOUT: %w", err)
		}
	}
	if value := get("RUNBOX_SHUTDOWN_TIMEOUT"); value != "" {
		if cfg.ShutdownTimeout, err = ParseDuration(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_SHUTDOWN_TIMEOUT: %w", err)
		}
	}
	if value := get("RUNBOX_TLS_CERT"); value != "" {
		cfg.TLSCert = value
	}
	if value := get("RUNBOX_TLS_KEY"); value != "" {
		cfg.TLSKey = value
	}
	if value := strings.ToLower(strings.TrimSpace(get("RUNBOX_LOG_FORMAT"))); value != "" {
		cfg.LogFormat = value
	}
	if value := get("RUNBOX_VERSION"); value != "" {
		cfg.Version = value
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}
