// Package config loads and validates Runbox settings.
package config

import (
	"time"

	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/sdk/go"
)

// Config holds HTTP settings and the execution policy advertised by the API.
type Config struct {
	Cluster
	Runner
	Persistence
	Pool
	Addr            string
	Token           string
	AdminEnabled    bool
	AdminAddr       string
	AdminToken      string
	AdminUIEnabled  bool
	AllowAnonymous  bool
	MaxRequestBytes int64
	MaxAttachments  int
	ShutdownTimeout time.Duration
	TLSCert         string
	TLSKey          string
	LogFormat       string
	Version         string
}

// Persistence contains service-only bootstrap options, never command environment.
type Persistence struct {
	DBDriver    string
	DBDSN       string
	CacheDriver string
	RedisURL    string
}

// Pool configures host-managed Docker sandbox containers.
type Pool struct {
	Enabled          bool
	DockerSocket     string
	SocketRoot       string
	Image            string
	ImageMirrors     []string
	AutoPull         bool
	DefaultRuntime   string
	EphemeralRuntime string
	IdleTTL          time.Duration
	WarmPoolSize     int
	ContainerCPUs    float64
	ContainerMemMB   int64
	ContainerPIDs    int64
}

// Runner contains only execution and storage settings. Credentials for the
// HTTP server stay outside the runner and its child processes.
type Runner struct {
	SweepInterval            time.Duration
	Network                  resource.NetworkConfig
	CgroupRoot               string
	AllowMissingCapabilities bool
	Root                     string
	MaxUploadBytes           int64
	MaxCommandBytes          int64
	MaxStdoutBytes           int
	MaxOutputFiles           int
	MaxOutputBytes           int64
	MaxBatchFiles            int
	MaxBatchBytes            int64
	Retention                time.Duration
	MinFreeBytes             int
	MinFreeInodes            int
	MaxConcurrency           int
	MaxIdentityConcurrency   int
	MaxQueue                 int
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
		RetentionSeconds: int64(c.Retention / time.Second),
		DefaultTimeout:   int64(c.DefaultTimeout / time.Second),
		MaxTimeout:       int64(c.MaxTimeout / time.Second),
	}
}
