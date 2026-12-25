package workspace

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"time"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// OutputSnapshot distinguishes files written by this command from files
// still in the one-second tolerance window of a previous command.
type OutputSnapshot struct {
	root   string
	since  time.Time
	recent map[string]fs.FileInfo
}

// SnapshotOutputs records recent artifacts without traversing source files.
func SnapshotOutputs(dir string) OutputSnapshot {
	snapshot := OutputSnapshot{
		root:   filepath.Join(dir, sandbox.KindOut),
		since:  time.Now().Add(-time.Second),
		recent: make(map[string]fs.FileInfo),
	}
	_ = filepath.WalkDir(snapshot.root, func(full string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && entry.Type().IsRegular() {
			if info, err := entry.Info(); err == nil && snapshot.candidate(info) {
				snapshot.recent[full] = info
			}
		}
		return nil
	})
	return snapshot
}

func (s OutputSnapshot) candidate(info fs.FileInfo) bool {
	return info.Mode().IsRegular() && info.Size() > 0 && !info.ModTime().Before(s.since)
}

// Collect returns changed regular files, in name order and within both limits.
func (s OutputSnapshot) Collect(maxFiles int, maxBytes int64) []sandbox.Output {
	outputs := make([]sandbox.Output, 0)
	var total int64
	_ = filepath.WalkDir(s.root, func(full string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		info, err := entry.Info()
		if err != nil || !s.candidate(info) {
			return nil
		}
		if old := s.recent[full]; old != nil && old.Size() == info.Size() && old.ModTime().Equal(info.ModTime()) && os.SameFile(old, info) {
			return nil
		}
		if maxFiles > 0 && len(outputs) >= maxFiles {
			return fs.SkipAll
		}
		if maxBytes > 0 && total+info.Size() > maxBytes {
			return nil
		}
		relative, err := filepath.Rel(s.root, full)
		if err != nil {
			return nil
		}
		relative = filepath.ToSlash(relative)
		total += info.Size()
		outputs = append(outputs, sandbox.Output{
			Name: relative,
			Path: path.Join(sandbox.KindOut, relative),
			Size: info.Size(),
		})
		return nil
	})
	sort.Slice(outputs, func(i, j int) bool { return outputs[i].Name < outputs[j].Name })
	return outputs
}
