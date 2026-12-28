package workspace

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"
	"time"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// BatchFile is one regular file selected for a batch download.
type BatchFile struct {
	Path    string
	root    string
	Size    int64
	ModTime time.Time
}

// Open streams the selected file without exposing its host path to HTTP handlers.
func (f BatchFile) Open() (io.ReadCloser, error) { return OpenRegular(f.root, f.Path) }

// BatchFiles resolves relative paths inside the identity workspace and returns
// the regular files they contain. Directories are walked without following
// symlinks.
func BatchFiles(ctx context.Context, workspace string, paths []string, maxFiles int, maxBytes int64) ([]BatchFile, error) {
	return BatchViewFiles(ctx, workspace, paths, maxFiles, maxBytes, View{})
}
func BatchViewFiles(ctx context.Context, workspace string, paths []string, maxFiles int, maxBytes int64, view View) ([]BatchFile, error) {
	if len(paths) == 0 {
		return nil, sandbox.BadRequest("at least one path is required")
	}
	if len(paths) > maxFiles {
		return nil, sandbox.BadRequest(fmt.Sprintf("archive accepts at most %d paths", maxFiles))
	}
	seen := make(map[string]bool)
	files := make([]BatchFile, 0)
	var total int64
	add := func(relative string, info fs.FileInfo) error {
		if seen[relative] {
			return nil
		}
		if len(files) >= maxFiles {
			return sandbox.BadRequest(fmt.Sprintf("batch exceeds %d files", maxFiles))
		}
		if info.Size() > maxBytes-total {
			return sandbox.BadRequest(fmt.Sprintf("batch exceeds %d bytes", maxBytes))
		}
		seen[relative] = true
		total += info.Size()
		files = append(files, BatchFile{
			Path:    relative,
			root:    view.Base(workspace, relative),
			Size:    info.Size(),
			ModTime: info.ModTime(),
		})
		return nil
	}

	// A selected merge directory includes its mounted children, even
	// before a shell materializes the workspace links. Open each root once.
	roots := map[string]*os.Root{}
	defer func() {
		for _, r := range roots {
			r.Close()
		}
	}()
	names := append([]string(nil), paths...)
	for _, t := range view.Targets {
		for _, dir := range paths {
			if strings.HasPrefix(t, dir+"/") {
				names = append(names, t)
				break
			}
		}
	}
	for _, raw := range names {
		relative, err := sandbox.NormalizeRel(raw)
		if err != nil {
			return nil, err
		}
		base := view.Base(workspace, relative)
		root := roots[base]
		if root == nil {
			root, err = os.OpenRoot(base)
			if err != nil {
				return nil, sandbox.NotFound("workspace not found")
			}
			roots[base] = root
		}
		if view.Protected(relative) && !view.Contains(relative) {
			if _, err := root.Lstat(relative); os.IsNotExist(err) {
				continue
			}
		}
		full, err := resolvedPath(base, relative)
		if err != nil {
			return nil, err
		}
		info, err := root.Lstat(full)
		if err != nil {
			return nil, sandbox.NotFound("path not found: " + relative)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, sandbox.BadRequest("symlinks are not downloadable: " + relative)
		}
		if info.IsDir() {
			walkErr := fs.WalkDir(root.FS(), full, func(current string, entry fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if err := ctx.Err(); err != nil {
					return err
				}
				if entry.Type()&os.ModeSymlink != 0 {
					return nil
				}
				if entry.IsDir() {
					return nil
				}
				entryInfo, err := entry.Info()
				if err != nil || !entryInfo.Mode().IsRegular() {
					return nil
				}
				return add(current, entryInfo)
			})
			if walkErr != nil {
				return nil, walkErr
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return nil, sandbox.BadRequest("not a regular file or directory: " + relative)
		}
		if err := add(full, info); err != nil {
			return nil, err
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}
