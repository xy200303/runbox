package workspace

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/xy200303/runbox/sdk/go"
)

type TextChange struct {
	Content []byte
	Edits   []TextEdit // nil means a complete PUT
}

// Keep an open handle to the parent for both the snapshot and the commit.
// Never replace a directory or a symlink to make room for an edit.
func textParent(dir, rel string, create bool, uid int) (*os.Root, string, error) {
	clean, err := sandbox.NormalizeRel(rel)
	if err != nil {
		return nil, "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, "", sandbox.NotFound("workspace not found")
	}
	parts := strings.Split(clean, "/")
	for _, part := range parts[:len(parts)-1] {
		child, err := textDir(root, part, create, uid)
		root.Close()
		if err != nil {
			return nil, "", err
		}
		root = child
	}
	return root, parts[len(parts)-1], nil
}

func textDir(parent *os.Root, name string, create bool, uid int) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) && create {
		if err := parent.Mkdir(name, 0o750); err != nil {
			return nil, err
		}
		if uid > 0 {
			if err := parent.Lchown(name, uid, uid); err != nil {
				return nil, err
			}
		}
	} else if err != nil {
		return nil, sandbox.NotFound("parent directory not found")
	} else if !info.IsDir() {
		return nil, sandbox.BadRequest("text paths require ordinary directories")
	}
	return parent.OpenRoot(name)
}

// textInfo checks the target without following a final symlink. A nil
// result means a complete write may create a new file.
func textInfo(root *os.Root, name string, allowMissing bool) (fs.FileInfo, error) {
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		if allowMissing {
			return nil, nil
		}
		return nil, sandbox.NotFound("file not found")
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, sandbox.BadRequest("text path must be a regular file")
	}
	return info, nil
}

func loadText(root *os.Root, name string, info fs.FileInfo, limit int64) ([]byte, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|nonblock, 0)
	if err != nil {
		return nil, sandbox.NotFound("file not found")
	}
	defer f.Close()
	// Only read the regular file we inspected, even if the path was swapped.
	current, err := f.Stat()
	if err != nil || !os.SameFile(info, current) {
		return nil, sandbox.NotFound("file not found")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, sandbox.TooLarge("text exceeds the file limit; use GET /v1/path with Range")
	}
	if !validText(data) {
		return nil, sandbox.UnsupportedMediaType("expected UTF-8 text without NUL bytes")
	}
	return data, nil
}

func ReadText(dir, rel string, q TextRange, limit int64) (TextPage, error) {
	root, name, err := textParent(dir, rel, false, 0)
	if err != nil {
		return TextPage{}, err
	}
	defer root.Close()
	info, err := textInfo(root, name, false)
	if err != nil {
		return TextPage{}, err
	}
	data, err := loadText(root, name, info, limit)
	if err != nil {
		return TextPage{}, err
	}
	return pageText(data, q)
}

// ChangeText runs under the same identity lock as Exec, uploads and removal.
// PUT only needs file metadata. PATCH matches against the content at execution time.
func ChangeText(dir, rel string, uid int, change TextChange, limit, quota int64) (bool, error) {
	data := change.Content
	if int64(len(data)) > limit {
		return false, sandbox.TooLarge("text exceeds the file limit")
	}
	if !validText(data) {
		return false, sandbox.UnsupportedMediaType("expected UTF-8 text without NUL bytes")
	}
	put := change.Edits == nil
	root, name, err := textParent(dir, rel, put, uid)
	if err != nil {
		return false, err
	}
	defer root.Close()
	info, err := textInfo(root, name, put)
	if err != nil {
		return false, err
	}
	mode := fs.FileMode(0o640)
	var oldSize int64
	if info != nil {
		mode = info.Mode().Perm()
		oldSize = info.Size()
	}
	if !put {
		original, err := loadText(root, name, info, limit)
		if err != nil {
			return false, err
		}
		data, err = editText(original, change.Edits, limit)
		if err != nil {
			return false, err
		}
	}
	if err := checkGrowth(dir, quota, int64(len(data))-oldSize); err != nil {
		return false, err
	}
	if err := storeFile(root, name, bytes.NewReader(data), limit, mode, uid); err != nil {
		return false, err
	}
	return info == nil, nil
}
