// Package runbox is the official pure-Go (CGO_ENABLED=0) SDK for Runbox, a self-hosted
// persistent Linux workspace sandbox for AI agents.
//
// Import path:
//
//	import "github.com/xy200303/runbox/sdk/go/runbox"
//
// Use [NewClient] for workspace command execution, stateful interpreter sessions, detached
// background jobs, structured text/patch edits, bare-disk fast file streaming, presigned browser
// URLs, WebSocket PTY terminals, and official MCP connections. Use [NewAdminClient] with the
// Master RUNBOX_TOKEN on the same :8099 port to issue isolated business space tokens
// ([AdminClient.CreateSpaceToken]), tune runtime policies, inspect container pools, and
// manage multi-host clusters.
package runbox

import (
	"context"
	"io"
	"time"
)

const (
	// SDKVersion is the Go SDK module version.
	SDKVersion = "0.6.14"

	// Version is an alias for SDKVersion sent in the User-Agent header.
	Version = SDKVersion

	// KindOut is the conventional workspace directory scanned for command output artifacts.
	KindOut = "out"

	DefaultMaxUploadBytes = 20 << 20
	DefaultMaxStdoutBytes = 200 << 10
	DefaultMaxOutputFiles = 20
	DefaultMaxOutputBytes = 200 << 20
	DefaultRetention      = 7 * 24 * time.Hour
	DefaultTimeout        = 60 * time.Second
	DefaultMaxTimeout     = 300 * time.Second
)

// Backend is the minimal workspace execution contract shared by [Client] and in-process executors.
type Backend interface {
	Enabled() bool
	SaveFile(ctx context.Context, identity Identity, name string, reader io.Reader, size int64) (string, error)
	OpenPath(ctx context.Context, identity Identity, path string) (io.ReadCloser, string, error)
	Exec(ctx context.Context, identity Identity, command string, timeout time.Duration) (*Result, error)
	List(ctx context.Context, identity Identity, path string) ([]ListEntry, error)
	DeleteWorkspace(ctx context.Context, identity Identity) error
}
