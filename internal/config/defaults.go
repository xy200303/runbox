package config

import (
	"time"

	"github.com/xy200303/runbox/sdk/go"
)

// Defaults returns fresh settings. The caller must provide an API key or
// explicitly enable anonymous access before starting an HTTP server.
func Defaults() Config {
	return Config{
		Runner: Runner{
			Root:            ".runbox",
			MaxUploadBytes:  sandbox.DefaultMaxUploadBytes,
			MaxCommandBytes: 64 << 10,
			MaxStdoutBytes:  sandbox.DefaultMaxStdoutBytes,
			MaxOutputFiles:  sandbox.DefaultMaxOutputFiles,
			MaxOutputBytes:  sandbox.DefaultMaxOutputBytes,
			MaxBatchFiles:   1000,
			MaxBatchBytes:   1 << 30,
			QuotaBytes:      sandbox.DefaultQuotaBytes,
			Retention:       sandbox.DefaultRetention,
			MaxConcurrency:  2,
			UIDMin:          20000,
			UIDMax:          62000,
			PipIndex:        "",
			NpmRegistry:     "",
			DefaultTimeout:  sandbox.DefaultTimeout,
			MaxTimeout:      sandbox.DefaultMaxTimeout,
		},
		Addr:            ":8099",
		MaxRequestBytes: 200 << 20,
		MaxAttachments:  64,
		SweepInterval:   time.Hour,
		ShutdownTimeout: 30 * time.Second,
		LogFormat:       "text",
		Version:         "dev",
	}
}
