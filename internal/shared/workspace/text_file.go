package workspace

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type TextChange struct {
	Content []byte
	Edits   []TextEdit // nil means a complete PUT
}

// fileInfo checks the target without following a final symlink. A nil
// result means a complete write may create a new file.
func fileInfo(root *os.Root, name string, allowMissing bool) (fs.FileInfo, error) {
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
		return nil, sandbox.BadRequest("path must be a regular file")
	}
	return info, nil
}

func loadText(root *os.Root, name string, limit int64) ([]byte, error) {
	return loadTextChecked(root, name, limit, false)
}

// EditorText only opens existing, single-link UTF-8 files. A save uses the same
// permission checks and atomic replacement as a restricted workspace upload.
func EditorText(dir, rel string, replacement *[]byte, limit int64) ([]byte, error) {
	root, name, err := fileParent(dir, rel, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := fileInfo(root, name, false)
	if err != nil {
		return nil, err
	}
	data, err := loadTextChecked(root, name, limit, true)
	if err != nil || replacement == nil {
		return data, err
	}
	if int64(len(*replacement)) > limit {
		return nil, sandbox.TooLarge("text exceeds the file limit")
	}
	if !validText(*replacement) {
		return nil, sandbox.UnsupportedMediaType("expected UTF-8 text without NUL bytes")
	}
	return nil, storeFile(root, name, bytes.NewReader(*replacement), limit, info, true)
}

func loadTextChecked(root *os.Root, name string, limit int64, restricted bool) ([]byte, error) {
	f, err := openChild(root, name, os.O_RDONLY|nonblock)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// Validate the object actually opened under the workspace root.
	current, err := f.Stat()
	if err != nil || !current.Mode().IsRegular() {
		return nil, sandbox.NotFound("file not found")
	}
	if restricted && !NoOtherLinks(f, current) {
		return nil, sandbox.Forbidden("multiple hard links not allowed")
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
	f, err := OpenRegular(dir, rel)
	if err != nil {
		return TextPage{}, err
	}
	defer f.Close()
	return streamPage(f, q, limit)
}

// ChangeText stages a complete result and commits it atomically.
// PUT only needs file metadata. PATCH matches against the content at execution time.
func ChangeText(dir, rel string, change TextChange, limit int64) (bool, error) {
	data := change.Content
	if int64(len(data)) > limit {
		return false, sandbox.TooLarge("text exceeds the file limit")
	}
	if !validText(data) {
		return false, sandbox.UnsupportedMediaType("expected UTF-8 text without NUL bytes")
	}
	put := change.Edits == nil
	root, name, err := fileParent(dir, rel, put)
	if err != nil {
		return false, err
	}
	defer root.Close()
	info, err := fileInfo(root, name, put)
	if err != nil {
		return false, err
	}
	if !put {
		original, err := loadText(root, name, limit)
		if err != nil {
			return false, err
		}
		data, err = editText(original, change.Edits, limit)
		if err != nil {
			return false, err
		}
	}
	if err := storeFile(root, name, bytes.NewReader(data), limit, info, false); err != nil {
		return false, err
	}
	return info == nil, nil
}
