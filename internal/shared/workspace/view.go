package workspace

import (
	"encoding/json"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const viewIndex = ".runbox-mounts"

// The index is private to the projector. Do not import or edit it via the file API.
func Reserved(rel string) bool {
	first, _, _ := strings.Cut(rel, "/")
	return strings.EqualFold(first, viewIndex)
}

func RegisteredLink(dir, rel string, info os.FileInfo) bool {
	if !ManagedLink(info) {
		return false
	}
	f, err := OpenRegular(dir, viewIndex)
	if err != nil {
		return false
	}
	defer f.Close()
	var v View
	return json.NewDecoder(io.LimitReader(f, 32<<20)).Decode(&v) == nil && slices.Contains(v.Targets, rel)
}

const ViewIndex = ".runbox-views.json"

// View describes only daemon-published paths. Never derive a read root from
// user-controlled filesystem entries, including links inside a workspace.
type View struct {
	Root    string
	GID     uint32
	Targets []string
}

// Targets are sorted at publication. Look up only the path's own
// ancestors instead of walking the entire set for every listed file.
func (v View) Contains(name string) bool {
	for name != "" && name != "." && name != "/" {
		if _, ok := slices.BinarySearch(v.Targets, name); ok {
			return true
		}
		name = path.Dir(name)
	}
	return false
}
func (v View) Protected(name string) bool {
	if v.Contains(name) {
		return true
	}
	prefix := name + "/"
	i, _ := slices.BinarySearch(v.Targets, prefix)
	return i < len(v.Targets) && strings.HasPrefix(v.Targets[i], prefix)
}
func (v View) AllowWrite(rel string) error {
	if v.Protected(rel) {
		return sandbox.Forbidden("read-only group mount or its parent")
	}
	return nil
}

func (v View) CheckOperation(op sandbox.FileOperation) error {
	if err := ValidateOperation(op); err != nil {
		return err
	}
	for _, rel := range op.Paths {
		if op.Action != "copy" {
			if err := v.AllowWrite(rel); err != nil {
				return err
			}
		}
		var dst string
		switch op.Action {
		case "rename":
			dst = path.Join(path.Dir(rel), op.Destination)
		case "copy", "move":
			dst = path.Join(op.Destination, path.Base(rel))
		}
		if dst != "" {
			if err := v.AllowWrite(dst); err != nil {
				return err
			}
		}
	}
	return nil
}

// Mark the writable merge directory separately from its read-only children.
func (v View) Entries(folder string, entries []sandbox.ListEntry, inject bool) []sandbox.ListEntry {
	if len(v.Targets) == 0 {
		return entries
	}
	seen := map[string]bool{}
	for i := range entries {
		item := &entries[i]
		seen[item.Path] = true
		item.ReadOnly = v.Contains(item.Path)
		item.Mounted = v.Protected(item.Path)
		if _, exact := slices.BinarySearch(v.Targets, item.Path); exact || item.Mounted && !item.ReadOnly {
			item.IsLink = false
			item.IsDir = true
		}
	}
	if inject && !v.Contains(folder) {
		prefix := ""
		if folder != "" {
			prefix = folder + "/"
		}
		for _, t := range v.Targets {
			rest, ok := strings.CutPrefix(t, prefix)
			if !ok {
				continue
			}
			name, _, _ := strings.Cut(rest, "/")
			rel := prefix + name
			if seen[rel] {
				continue
			}
			seen[rel] = true
			entries = append(entries, sandbox.ListEntry{Name: name, Path: rel, IsDir: true, Mounted: true, ReadOnly: v.Contains(rel)})
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	}
	return entries
}

// Copy mounted content into the user's own directory, preserving the same
// staging, no-overwrite and byte budget rules as normal workspace copies.
func (v View) Manage(dir string, op sandbox.FileOperation, limit int64) ([]sandbox.FileOutcome, error) {
	if err := v.CheckOperation(op); err != nil {
		return nil, err
	}
	if op.Action != "copy" {
		return Manage(dir, op, limit)
	}
	return manage(dir, op, limit, v)
}

func (v View) Base(dir, name string) string {
	if v.Contains(name) {
		return v.Root
	}
	return dir
}

func (v View) CheckConflicts(dir string) error {
	if len(v.Targets) == 0 {
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, t := range v.Targets {
		cur := ""
		for _, part := range strings.Split(t, "/") {
			cur = path.Join(cur, part)
			info, err := root.Lstat(cur)
			if os.IsNotExist(err) {
				break
			}
			if err != nil {
				return err
			}
			if cur == t && recognizedLink(dir, cur, info) {
				break
			}
			if !info.IsDir() || cur == t {
				return sandbox.Conflict("mount_conflict", "private path conflicts with group mount: "+cur)
			}
		}
	}
	return nil
}

func (v View) Source(t string) string { return filepath.Join(v.Root, filepath.FromSlash(t)) }
