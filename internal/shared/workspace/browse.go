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
	return View{}.Browse(dir, rel, offset)
}

// Browse appends missing virtual entries after paginating physical names.
// Physical links are decorated in place and never repeated on the last page.
func (v View) Browse(dir, rel string, offset int) (sandbox.DirectoryPage, error) {
	const size = 100
	page := sandbox.DirectoryPage{Entries: []sandbox.ListEntry{}, ReadOnly: v.Contains(rel)}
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
	folderName := rel
	if rel == "" {
		rel = "."
	}
	virtual := func(skip int) (sandbox.DirectoryPage, error) {
		if page.Next != 0 || len(v.Targets) == 0 || page.ReadOnly {
			return page, nil
		}
		for _, item := range v.Entries(folderName, nil, true) {
			if _, err := root.Lstat(item.Path); !os.IsNotExist(err) {
				continue
			}
			if skip > 0 {
				skip--
				continue
			}
			if len(page.Entries) >= size {
				page.Next = offset + size
				break
			}
			page.Entries = append(page.Entries, item)
		}
		return page, nil
	}
	folder, err := openChild(root, rel, os.O_RDONLY|nonblock)
	if os.IsNotExist(err) && v.Protected(folderName) && !page.ReadOnly {
		return virtual(offset)
	}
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
			return virtual(left)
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
		if ManagedMetadata(full, stat) {
			continue
		}
		page.Entries = append(page.Entries, sandbox.ListEntry{Name: name, Path: full, Size: stat.Size(), IsDir: stat.IsDir(), IsLink: stat.Mode()&os.ModeSymlink != 0, Modified: stat.ModTime().UTC().Format(time.RFC3339)})
	}
	page.Entries = v.Entries(folderName, page.Entries, false)
	return virtual(0)
}
