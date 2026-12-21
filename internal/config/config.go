// Package config loads and validates Runbox settings.
package config

import (
	"time"

	"github.com/xy200303/runbox/sdk/go"
)

// Config holds HTTP settings and the execution policy advertised by the API.
type Config struct {
	Runner
	Addr            string
	APIKey          string
	AllowAnonymous  bool
	MaxRequestBytes int64
	MaxAttachments  int
	SweepInterval   time.Duration
	ShutdownTimeout time.Duration
	TLSCert         string
	TLSKey          string
	LogFormat       string
	Version         string
}

// Runner contains only execution and storage settings. Credentials for the
// HTTP server stay outside the runner and its child processes.
type Runner struct {
	AllowMissingCapabilities bool
	Root                     string
	MaxUploadBytes           int64
	MaxCommandBytes          int64
	MaxStdoutBytes           int
	MaxOutputFiles           int
	MaxOutputBytes           int64
	MaxBatchFiles            int
	MaxBatchBytes            int64
	QuotaBytes               int64
	Retention                time.Duration
	MaxConcurrency           int
	UIDMin                   int
	UIDMax                   int
	PipIndex                 string
	NpmRegistry              string
	DefaultTimeout           time.Duration
	MaxTimeout               time.Duration
}

// Limits returns the advertised resource envelope.
func (c Config) Limits() sandbox.Limits {
	return sandbox.Limits{
		MaxUploadBytes:   c.MaxUploadBytes,
		MaxCommandBytes:  c.MaxCommandBytes,
		MaxAttachments:   c.MaxAttachments,
		MaxStdoutBytes:   c.MaxStdoutBytes,
		MaxOutputFiles:   c.MaxOutputFiles,
		MaxOutputBytes:   c.MaxOutputBytes,
		MaxBatchFiles:    c.MaxBatchFiles,
		MaxBatchBytes:    c.MaxBatchBytes,
		QuotaBytes:       c.QuotaBytes,
		RetentionSeconds: int64(c.Retention / time.Second),
		DefaultTimeout:   int64(c.DefaultTimeout / time.Second),
		MaxTimeout:       int64(c.MaxTimeout / time.Second),
	}
}
