package workspace

import (
	"errors"
	"io"
	"os"
	"path"
	"time"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// Browse never enumerates the whole tree. Discard only names up to the
// requested offset, then stat at most one page. An active directory can
// change between pages, so the cursor is best-effort, not a snapshot.
func Browse(dir, rel string, offset int) (sandbox.DirectoryPage, error) {
	const size = 100
	page := sandbox.DirectoryPage{Entries: []sandbox.ListEntry{}}
	if offset < 0 || offset > 10000000 {
		return page, sandbox.BadRequest("invalid directory offset")
	}
	if rel != "" {
		if _, err := sandbox.NormalizeRel(rel); err != nil {
			return page, err
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return page, err
	}
	defer root.Close()
	if rel == "" {
		rel = "."
	}
	folder, err := openChild(root, rel, os.O_RDONLY|nonblock)
	if err != nil {
		return page, err
	}
	defer folder.Close()
	info, err := folder.Stat()
	if err != nil {
		return page, err
	}
	if !info.IsDir() {
		return page, sandbox.BadRequest("expected a directory")
	}
	for left := offset; left > 0; {
		skipped, err := folder.Readdirnames(min(left, 1024))
		if errors.Is(err, io.EOF) {
			return page, nil
		}
		if err != nil {
			return page, err
		}
		left -= len(skipped)
	}
	entries, err := folder.ReadDir(size + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return page, err
	}
	if len(entries) > size {
		page.Next = offset + size
		entries = entries[:size]
	}
	for _, entry := range entries {
		name := entry.Name()
		full := path.Join(rel, name)
		stat, err := root.Lstat(full)
		if err != nil {
			continue
		}
		page.Entries = append(page.Entries, sandbox.ListEntry{Name: name, Path: full, Size: stat.Size(), IsDir: stat.IsDir(), IsLink: stat.Mode()&os.ModeSymlink != 0, Modified: stat.ModTime().UTC().Format(time.RFC3339)})
	}
	return page, nil
}
