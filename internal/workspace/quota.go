package workspace

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/xy200303/runbox/sdk/go"
)

// Scan enforces the soft quota and snapshots recent output metadata in
// one walk. With quota disabled only the output directory needs scanning.
func Scan(dir string, limit int64) (OutputSnapshot, error) {
	snapshot := newSnapshot(dir)
	err := walkUsage(dir, limit, 0, &snapshot)
	return snapshot, err
}

// checkGrowth reserves room for the net increase from a single replacement.
// Shrinking a file is allowed even if a command previously exceeded the quota.
func checkGrowth(dir string, limit, growth int64) error {
	if limit == 0 || growth <= 0 {
		return nil
	}
	if growth > limit {
		return sandbox.Conflict("quota_exceeded", "text exceeds the workspace quota")
	}
	return walkUsage(dir, limit, growth, nil)
}

func walkUsage(dir string, limit, total int64, snapshot *OutputSnapshot) error {
	root := dir
	outputPrefix := ""
	if snapshot != nil {
		outputPrefix = snapshot.root + string(filepath.Separator)
		if limit == 0 {
			root = snapshot.root
		}
	}
	return filepath.WalkDir(root, func(full string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		if limit > 0 && info.Size() > limit-total {
			return sandbox.Conflict("quota_exceeded",
				fmt.Sprintf("workspace exceeds the %d byte quota; free space with DELETE /v1/path?path=... or DELETE /v1/workspace", limit))
		}
		total += info.Size()
		if snapshot != nil && strings.HasPrefix(full, outputPrefix) && snapshot.candidate(info) {
			snapshot.recent[full] = info
		}
		return nil
	})
}
