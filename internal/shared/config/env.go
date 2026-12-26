package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Load reads configuration from the process environment.
func Load() (Config, error) { return FromEnv(os.Getenv) }

// FromEnv reads configuration through get, which makes the loader testable.
func FromEnv(get func(string) string) (Config, error) {
	cfg := Defaults()
	rawRole := stringOr(get("RUNBOX_ROLE"), cfg.Role)
	normRole, reqCluster, err := NormalizeRole(rawRole)
	if err != nil {
		return Config{}, err
	}
	cfg.Role = normRole
	cfg.requireCluster = reqCluster

	if strings.EqualFold(strings.TrimSpace(rawRole), Standalone) &&
		(get("RUNBOX_CONTROLLER_URL") != "" || get("RUNBOX_ADVERTISE_URL") != "" || get("RUNBOX_JOIN_TOKEN") != "") {
		return Config{}, fmt.Errorf("cluster options require server or worker role")
	}

	cfg.ControllerURL = strings.TrimSpace(get("RUNBOX_CONTROLLER_URL"))
	cfg.AdvertiseURL = strings.TrimSpace(get("RUNBOX_ADVERTISE_URL"))
	cfg.JoinToken = get("RUNBOX_JOIN_TOKEN")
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
	roToken, err := loadToken(get, "RUNBOX_READONLY_TOKEN")
	if err != nil {
		return Config{}, err
	}
	if roToken != "" && roToken == token {
		return Config{}, fmt.Errorf("RUNBOX_READONLY_TOKEN must differ from RUNBOX_TOKEN")
	}
	cfg.ReadOnlyToken = roToken
	cfg.AdminAddr = strings.TrimSpace(get("RUNBOX_ADMIN_ADDR"))

	boolValue, err := parseBool(get("RUNBOX_ALLOW_ANONYMOUS"), false)
	if err != nil {
		return Config{}, fmt.Errorf("RUNBOX_ALLOW_ANONYMOUS: %w", err)
	}
	cfg.AllowAnonymous = boolValue

	adminDefault := cfg.Role != Worker && !cfg.AllowAnonymous
	if cfg.AdminEnabled, err = parseBool(get("RUNBOX_ADMIN_ENABLED"), adminDefault); err != nil {
		return Config{}, fmt.Errorf("RUNBOX_ADMIN_ENABLED: %w", err)
	}
	ui := stringOr(get("RUNBOX_ADMIN_UI_ENABLED"), get("RUNBOX_CONSOLE_ENABLED"))
	if cfg.AdminUIEnabled, err = parseBool(ui, true); err != nil {
		return Config{}, fmt.Errorf("RUNBOX_ADMIN_UI_ENABLED: %w", err)
	}

	cfg.Root = stringOr(get("RUNBOX_ROOT"), cfg.Root)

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
	for key, target := range map[string]*int{
		"RUNBOX_MIN_FREE_INODES":          &cfg.MinFreeInodes,
		"RUNBOX_MAX_IDENTITY_CONCURRENCY": &cfg.MaxIdentityConcurrency,
		"RUNBOX_MAX_QUEUE":                &cfg.MaxQueue,
	} {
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
	if cfg.Pool.Enabled, err = parseBool(get("RUNBOX_POOL_ENABLED"), false); err != nil {
		return Config{}, fmt.Errorf("RUNBOX_POOL_ENABLED: %w", err)
	}
	cfg.Pool.DockerSocket = stringOr(get("RUNBOX_DOCKER_SOCKET"), cfg.Pool.DockerSocket)
	cfg.Pool.SocketRoot = stringOr(get("RUNBOX_POOL_SOCK_DIR"), cfg.Pool.SocketRoot)
	cfg.Pool.Image = stringOr(get("RUNBOX_POOL_IMAGE"), cfg.Pool.Image)
	if rawMirrors := strings.TrimSpace(get("RUNBOX_IMAGE_MIRRORS")); rawMirrors != "" {
		var mirrors []string
		for _, part := range strings.FieldsFunc(rawMirrors, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' }) {
			m := strings.Trim(strings.TrimSpace(part), "/")
			m = strings.TrimPrefix(strings.TrimPrefix(m, "https://"), "http://")
			m = strings.Trim(m, "/")
			if m != "" {
				mirrors = append(mirrors, m)
			}
		}
		cfg.Pool.ImageMirrors = mirrors
	}
	if cfg.Pool.AutoPull, err = parseBool(get("RUNBOX_POOL_AUTO_PULL"), cfg.Pool.AutoPull); err != nil {
		return Config{}, fmt.Errorf("RUNBOX_POOL_AUTO_PULL: %w", err)
	}
	cfg.Pool.DefaultRuntime = stringOr(get("RUNBOX_POOL_RUNTIME"), cfg.Pool.DefaultRuntime)
	cfg.Pool.EphemeralRuntime = stringOr(get("RUNBOX_EPHEMERAL_RUNTIME"), cfg.Pool.EphemeralRuntime)
	if value := get("RUNBOX_DEDICATED_IDLE_TTL"); value != "" {
		if cfg.Pool.IdleTTL, err = ParseDuration(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_DEDICATED_IDLE_TTL: %w", err)
		}
	}
	if value := get("RUNBOX_WARM_POOL_SIZE"); value != "" {
		if cfg.Pool.WarmPoolSize, err = parseInt(value); err != nil {
			return Config{}, fmt.Errorf("RUNBOX_WARM_POOL_SIZE: %w", err)
		}
	}
	if value := strings.TrimSpace(get("RUNBOX_CONTAINER_CPUS")); value != "" {
		f, e := strconv.ParseFloat(value, 64)
		if e != nil || f <= 0 {
			return Config{}, fmt.Errorf("RUNBOX_CONTAINER_CPUS must be positive")
		}
		cfg.Pool.ContainerCPUs = f
	}
	if value := get("RUNBOX_CONTAINER_MEMORY_MB"); value != "" {
		n, e := parseInt(value)
		if e != nil {
			return Config{}, fmt.Errorf("RUNBOX_CONTAINER_MEMORY_MB: %w", e)
		}
		cfg.Pool.ContainerMemMB = int64(n)
	}
	if value := get("RUNBOX_CONTAINER_PIDS"); value != "" {
		n, e := parseInt(value)
		if e != nil {
			return Config{}, fmt.Errorf("RUNBOX_CONTAINER_PIDS: %w", e)
		}
		cfg.Pool.ContainerPIDs = int64(n)
	}
	if cfg.Schedulable, err = parseBool(get("RUNBOX_SCHEDULABLE"), true); err != nil {
		return Config{}, fmt.Errorf("RUNBOX_SCHEDULABLE: %w", err)
	}
	if cfg.AllowHTTPCluster, err = parseBool(get("RUNBOX_ALLOW_HTTP_CLUSTER"), false); err != nil {
		return Config{}, fmt.Errorf("RUNBOX_ALLOW_HTTP_CLUSTER: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	if cfg.Role == Worker {
		cfg.ControllerURL, _ = EndpointWithScheme(cfg.ControllerURL, cfg.AllowHTTPCluster)
		cfg.AdvertiseURL, _ = EndpointWithScheme(cfg.AdvertiseURL, cfg.AllowHTTPCluster)
	} else if cfg.IsClusterServer() {
		if cfg.ControllerURL == "" {
			cfg.ControllerURL = cfg.AdvertiseURL
		}
		if cfg.AdvertiseURL == "" {
			cfg.AdvertiseURL = cfg.ControllerURL
		}
		cfg.ControllerURL, _ = EndpointWithScheme(cfg.ControllerURL, cfg.AllowHTTPCluster)
		cfg.AdvertiseURL, _ = EndpointWithScheme(cfg.AdvertiseURL, cfg.AllowHTTPCluster)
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
