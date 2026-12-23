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
	cfg.Role = stringOr(get("RUNBOX_ROLE"), cfg.Role)
	cfg.ControllerURL = get("RUNBOX_CONTROLLER_URL")
	cfg.AdvertiseURL = get("RUNBOX_ADVERTISE_URL")
	cfg.JoinToken = get("RUNBOX_JOIN_TOKEN")
	cfg.RestoreToken = get("RUNBOX_RESTORE_TOKEN")
	cfg.JoinKey = get("RUNBOX_JOIN_KEY")
	if get("RUNBOX_JOIN_TOKEN_FILE") != "" {
		return Config{}, fmt.Errorf("use RUNBOX_JOIN_TOKEN directly")
	}
	cfg.DBDriver = stringOr(get("RUNBOX_DB_DRIVER"), cfg.DBDriver)
	cfg.DBDSN = get("RUNBOX_DB_DSN")
	cfg.CacheDriver = stringOr(get("RUNBOX_CACHE_DRIVER"), cfg.CacheDriver)
	cfg.RedisURL = get("RUNBOX_REDIS_URL")
	cfg.Addr = stringOr(get("RUNBOX_ADDR"), cfg.Addr)
	token, err := loadToken(get, "RUNBOX_TOKEN")
	if err != nil {
		return Config{}, err
	}
	cfg.Token = token
	cfg.AdminAddr = stringOr(get("RUNBOX_ADMIN_ADDR"), cfg.AdminAddr)
	if cfg.AdminToken, err = loadToken(get, "RUNBOX_ADMIN_TOKEN"); err != nil {
		return Config{}, err
	}
	if cfg.AdminEnabled, err = parseBool(get("RUNBOX_ADMIN_ENABLED"), false); err != nil {
		return Config{}, fmt.Errorf("RUNBOX_ADMIN_ENABLED: %w", err)
	}
	// Respect an explicit UI opt-out on existing 0.4 deployments.
	ui := stringOr(get("RUNBOX_ADMIN_UI_ENABLED"), get("RUNBOX_CONSOLE_ENABLED"))
	if cfg.AdminUIEnabled, err = parseBool(ui, true); err != nil {
		return Config{}, fmt.Errorf("RUNBOX_ADMIN_UI_ENABLED: %w", err)
	}
	cfg.Root = stringOr(get("RUNBOX_ROOT"), cfg.Root)
	cfg.CgroupRoot = get("RUNBOX_CGROUP_ROOT")
	cfg.Network.Object = get("RUNBOX_NETWORK_BPF_OBJECT")
	cfg.Network.AllowCIDRs = get("RUNBOX_NETWORK_ALLOW_CIDRS")
	cfg.Network.ProtectedCIDRs = get("RUNBOX_NETWORK_PROTECTED_CIDRS")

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
	if value := get("RUNBOX_MIN_FREE_BYTES"); value != "" && value != "0" {
		n, e := ParseBytes(value)
		if e != nil || int64(int(n)) != n {
			return Config{}, fmt.Errorf("invalid RUNBOX_MIN_FREE_BYTES")
		}
		cfg.MinFreeBytes = int(n)
	}
	for key, target := range map[string]*int{"RUNBOX_MIN_FREE_INODES": &cfg.MinFreeInodes, "RUNBOX_MAX_IDENTITY_CONCURRENCY": &cfg.MaxIdentityConcurrency, "RUNBOX_MAX_QUEUE": &cfg.MaxQueue} {
		if value := get(key); value != "" {
			if *target, err = parseInt(value); err != nil {
				return Config{}, fmt.Errorf("%s: %w", key, err)
			}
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
	if cfg.Role != Standalone {
		cfg.ControllerURL, _ = Endpoint(cfg.ControllerURL)
	}
	if cfg.Role == Worker {
		cfg.AdvertiseURL, _ = Endpoint(cfg.AdvertiseURL)
	}
	return cfg, nil
}

// loadToken accepts one bootstrap source and never includes its value in an error.
func loadToken(get func(string) string, key string) (string, error) {
	value, file := get(key), get(key+"_FILE")
	if file != "" {
		if value != "" {
			return "", fmt.Errorf("set only one of %s or %s_FILE", key, key)
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("read %s_FILE: %w", key, err)
		}
		value = strings.TrimRight(string(data), "\r\n")
		if value == "" {
			return "", fmt.Errorf("%s_FILE is empty", key)
		}
	}
	for _, ch := range value {
		if ch < 0x21 || ch > 0x7e {
			return "", fmt.Errorf("%s must contain visible ASCII without spaces", key)
		}
	}
	return value, nil
}
