package config

import (
	"fmt"
	"net/url"
	"runtime"
	"strings"
	"time"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// Validate rejects combinations that would be unsafe or nonsensical.
func (c Config) Validate() error {
	if c.DBDriver != "sqlite" && c.DBDriver != "postgres" {
		return fmt.Errorf("RUNBOX_DB_DRIVER must be sqlite or postgres")
	}
	if (c.DBDriver == "postgres") != (strings.TrimSpace(c.DBDSN) != "") {
		return fmt.Errorf("set RUNBOX_DB_DSN only and always for postgres")
	}
	if c.CacheDriver != "memory" && c.CacheDriver != "redis" {
		return fmt.Errorf("RUNBOX_CACHE_DRIVER must be memory or redis")
	}
	if c.CacheDriver == "redis" {
		uri, err := url.Parse(c.RedisURL)
		if err != nil || uri.Hostname() == "" || (uri.Scheme != "redis" && uri.Scheme != "rediss") {
			return fmt.Errorf("RUNBOX_REDIS_URL must be an absolute Redis URL")
		}
	} else if c.RedisURL != "" {
		return fmt.Errorf("RUNBOX_REDIS_URL requires redis cache")
	}
	if strings.TrimSpace(c.Addr) == "" {
		return fmt.Errorf("RUNBOX_ADDR must not be empty")
	}
	if err := c.validateCluster(); err != nil {
		return err
	}
	if c.Role != Worker && c.Token == "" && !c.AllowAnonymous {
		return fmt.Errorf("RUNBOX_TOKEN is required (set RUNBOX_ALLOW_ANONYMOUS=1 only for local development)")
	}
	if c.AdminEnabled {
		if c.AllowAnonymous {
			return fmt.Errorf("management requires authenticated data access")
		}
		if strings.TrimSpace(c.AdminAddr) != "" && c.AdminAddr == c.Addr {
			return fmt.Errorf("RUNBOX_ADMIN_ADDR must differ from RUNBOX_ADDR when set (leave empty for single-port :8099)")
		}
	}
	if c.MaxAttachments <= 0 {
		return fmt.Errorf("RUNBOX_MAX_ATTACHMENTS must be positive")
	}
	if c.MaxRequestBytes < c.MaxUploadBytes {
		return fmt.Errorf("RUNBOX_MAX_REQUEST_BYTES must be >= RUNBOX_MAX_UPLOAD_BYTES")
	}
	if c.ShutdownTimeout <= 0 {
		return fmt.Errorf("RUNBOX_SHUTDOWN_TIMEOUT must be positive")
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		return fmt.Errorf("RUNBOX_TLS_CERT and RUNBOX_TLS_KEY must be set together")
	}
	if c.LogFormat != "text" && c.LogFormat != "json" {
		return fmt.Errorf("RUNBOX_LOG_FORMAT must be text or json")
	}
	if c.SweepInterval <= 0 {
		return fmt.Errorf("RUNBOX_SWEEP_INTERVAL must be positive")
	}
	if c.Pool.WarmPoolSize < 0 || c.Pool.WarmPoolSize > 64 {
		return fmt.Errorf("RUNBOX_WARM_POOL_SIZE must be 0..64")
	}
	if c.Pool.IdleTTL <= 0 {
		return fmt.Errorf("RUNBOX_DEDICATED_IDLE_TTL must be positive")
	}
	if c.Pool.ContainerMemMB < 64 || c.Pool.ContainerPIDs < 16 {
		return fmt.Errorf("container memory (>=64MB) and pids (>=16) limits are invalid")
	}
	return c.Runner.Validate()
}

// Validate checks the invariants required by the execution engine.
func (c Runner) Validate() error {
	if strings.TrimSpace(c.Root) == "" {
		return fmt.Errorf("RUNBOX_ROOT must not be empty")
	}
	l := c.GatewayLimits()
	for _, seconds := range []int{l.RetentionSeconds, l.SweepIntervalSeconds} {
		if seconds < 0 || int64(seconds) > 9223372036 {
			return sandbox.BadRequest("invalid cleanup duration")
		}
	}
	if l.MinFreeBytes < 0 || l.MinFreeInodes < 0 {
		return sandbox.BadRequest("volume thresholds must be nonnegative")
	}
	if runtime.GOOS != "linux" && (l.MinFreeBytes > 0 || l.MinFreeInodes > 0) {
		return sandbox.BadRequest("volume thresholds require Linux")
	}
	if l.MaxConcurrency < 0 || l.MaxConcurrency > 4096 {
		return sandbox.BadRequest("max_concurrency must be 0..4096")
	}
	if l.MaxIdentityConcurrency < 0 || l.MaxIdentityConcurrency > 4096 {
		return sandbox.BadRequest("max_identity_concurrency must be 0..4096")
	}
	if l.MaxQueue < 0 || l.MaxQueue > 4096 {
		return sandbox.BadRequest("max_queue must be 0..4096")
	}
	if c.UIDMin < 1 || c.UIDMax <= c.UIDMin || c.UIDMax > 1<<31 || c.UIDMax-c.UIDMin > 100000 {
		return fmt.Errorf("RUNBOX_UID_MIN/RUNBOX_UID_MAX must form a range of 1..100000 below 2^31")
	}
	if c.MaxUploadBytes <= 0 {
		return fmt.Errorf("RUNBOX_MAX_UPLOAD_BYTES must be positive")
	}
	if c.MaxCommandBytes <= 0 {
		return fmt.Errorf("RUNBOX_MAX_COMMAND_BYTES must be positive")
	}
	if c.MaxStdoutBytes < 1024 {
		return fmt.Errorf("RUNBOX_MAX_STDOUT_BYTES must be at least 1024")
	}
	if c.MaxOutputFiles < 0 || c.MaxOutputBytes < 0 {
		return fmt.Errorf("limits must not be negative")
	}
	if c.MaxBatchFiles <= 0 || c.MaxBatchBytes <= 0 {
		return fmt.Errorf("RUNBOX_MAX_BATCH_FILES and RUNBOX_MAX_BATCH_BYTES must be positive")
	}
	if c.Retention <= 0 {
		return fmt.Errorf("RUNBOX_RETENTION must be positive")
	}
	if c.DefaultTimeout <= 0 || c.MaxTimeout < c.DefaultTimeout {
		return fmt.Errorf("RUNBOX_MAX_TIMEOUT must be >= RUNBOX_DEFAULT_TIMEOUT > 0")
	}
	return nil
}

func (c Runner) GatewayLimits() sandbox.AdmissionLimits {
	return sandbox.AdmissionLimits{
		RetentionSeconds:       int(c.Retention / time.Second),
		SweepIntervalSeconds:   int(c.SweepInterval / time.Second),
		MaxConcurrency:         c.MaxConcurrency,
		MaxIdentityConcurrency: c.MaxIdentityConcurrency,
		MaxQueue:               c.MaxQueue,
		MinFreeBytes:           c.MinFreeBytes,
		MinFreeInodes:          c.MinFreeInodes,
	}
}
