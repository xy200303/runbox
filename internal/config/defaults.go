package config

import (
	"time"

	"github.com/xy200303/runbox/sdk/go"
)

// Defaults returns fresh settings. The caller must provide a token or
// explicitly enable anonymous access before starting an HTTP server.
func Defaults() Config {
	return Config{
		Cluster:     Cluster{Role: Standalone},
		Persistence: Persistence{DBDriver: "sqlite", CacheDriver: "memory"},
		Runner: Runner{
			SweepInterval:   time.Hour,
			Root:            ".runbox",
			MaxUploadBytes:  sandbox.DefaultMaxUploadBytes,
			MaxCommandBytes: 64 << 10,
			MaxStdoutBytes:  sandbox.DefaultMaxStdoutBytes,
			MaxOutputFiles:  sandbox.DefaultMaxOutputFiles,
			MaxOutputBytes:  sandbox.DefaultMaxOutputBytes,
			MaxBatchFiles:   1000,
			MaxBatchBytes:   1 << 30,
			Retention:       sandbox.DefaultRetention,
			MaxConcurrency:  0,
			UIDMin:          20000,
			UIDMax:          62000,
			PipIndex:        "",
			NpmRegistry:     "",
			DefaultTimeout:  sandbox.DefaultTimeout,
			MaxTimeout:      sandbox.DefaultMaxTimeout,
		},
		Addr:            ":8099",
		AdminAddr:       "127.0.0.1:8100",
		ConsoleEnabled:  true,
		MaxRequestBytes: 200 << 20,
		MaxAttachments:  64,
		ShutdownTimeout: 30 * time.Second,
		LogFormat:       "text",
		Version:         "dev",
	}
}
