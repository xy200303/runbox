package config

import (
	"os"
	"path/filepath"
	"runtime"
	"time"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// DefaultDockerEndpoint returns the platform-native Docker Engine API socket or named pipe.
func DefaultDockerEndpoint() string {
	if runtime.GOOS == "windows" {
		return "//./pipe/docker_engine"
	}
	return "/var/run/docker.sock"
}

// DefaultPoolSocketRoot returns the host directory for bind-mounted UDS pod sockets.
func DefaultPoolSocketRoot() string {
	if runtime.GOOS == "windows" {
		return filepath.Join(os.TempDir(), "runbox-pods")
	}
	return "/run/runbox/pods"
}

// Defaults returns fresh settings for single-port (:8099) server mode.
func Defaults() Config {
	return Config{
		Cluster:     Cluster{Role: ServerRole, Schedulable: true},
		Persistence: Persistence{DBDriver: "sqlite", CacheDriver: "memory"},
		Pool: Pool{
			DockerSocket:     DefaultDockerEndpoint(),
			SocketRoot:       DefaultPoolSocketRoot(),
			Image:            "xy200303/runbox:v" + sandbox.Version,
			AutoPull:         true,
			DefaultRuntime:   sandbox.RuntimeRunc,
			EphemeralRuntime: sandbox.RuntimeRunsc,
			IdleTTL:          10 * time.Minute,
			WarmPoolSize:     1,
			ContainerCPUs:    2,
			ContainerMemMB:   2048,
			ContainerPIDs:    256,
		},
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
		AdminEnabled:    true,
		AdminAddr:       "",
		AdminUIEnabled:  true,
		MaxRequestBytes: 200 << 20,
		MaxAttachments:  64,
		ShutdownTimeout: 30 * time.Second,
		LogFormat:       "text",
		Version:         "dev",
	}
}
