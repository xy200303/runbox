// Package contract defines the group asset publication shared by the host,
// container pool and cluster controller. Paths are always relative.
package contract

import (
	"context"
	"io"

	"github.com/xy200303/runbox/internal/shared/workspace"
)

type Entry struct {
	Path       string `json:"path"`
	Digest     string `json:"digest,omitempty"`
	Size       int64  `json:"size,omitempty"`
	Executable bool   `json:"executable,omitempty"`
}

type Manifest struct {
	Group   string   `json:"group"`
	Targets []string `json:"targets"`
	Entries []Entry  `json:"entries"`
}

type Source interface {
	HasMounts(string) bool
	Revisions() map[string]string
	Manifest(string, string) (Manifest, error)
	OpenFile(string, string, string) (io.ReadCloser, error)
}
type Fetch func(context.Context, string, string, string) (io.ReadCloser, error)
type Replica interface {
	Revisions() map[string]string
	Replicate(context.Context, map[string]string, Fetch) error
	Expect(map[string]string)
}
type Views interface {
	View(string) (workspace.View, error)
}

type Pool interface {
	Views
	BindRoot(string) (string, error)
}
