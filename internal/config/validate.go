package config

import (
	"fmt"
	"strings"
)

// Validate rejects combinations that would be unsafe or nonsensical.
func (c Config) Validate() error {
	if strings.TrimSpace(c.Addr) == "" {
		return fmt.Errorf("RUNBOX_ADDR must not be empty")
	}
	if c.APIKey == "" && !c.AllowAnonymous {
		return fmt.Errorf("RUNBOX_API_KEY is required (set RUNBOX_ALLOW_ANONYMOUS=1 only for local development)")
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
	return c.Runner.Validate()
}

// Validate checks the invariants required by the execution engine.
func (c Runner) Validate() error {
	if strings.TrimSpace(c.Root) == "" {
		return fmt.Errorf("RUNBOX_ROOT must not be empty")
	}
	if c.MaxConcurrency <= 0 || c.MaxConcurrency > 4096 {
		return fmt.Errorf("RUNBOX_MAX_CONCURRENCY must be between 1 and 4096")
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
	if c.MaxOutputFiles < 0 || c.MaxOutputBytes < 0 || c.QuotaBytes < 0 {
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
