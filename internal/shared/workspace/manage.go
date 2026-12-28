package workspace

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// Validate the entire selection before applying any item. The web file
// manager operates on a single directory page, never the workspace root.
func ValidateOperation(op sandbox.FileOperation) error {
	bad := sandbox.BadRequest("invalid file operation")
	if len(op.Paths) == 0 || len(op.Paths) > 100 {
		return bad
	}
	if len(op.Destination) > 4096 {
		return bad
	}
	switch op.Action {
	case "create", "mkdir":
		if len(op.Paths) != 1 || op.Destination != "" {
			return bad
		}
	case "rename":
		if len(op.Paths) != 1 || strings.Contains(op.Destination, "/") || op.Destination == "" {
			return bad
		}
	case "move", "copy":
	case "delete":
		if op.Destination != "" {
			return bad
		}
	default:
		return bad
	}
	if op.Destination != "" {
		if _, err := sandbox.NormalizeRel(op.Destination); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	for _, rel := range op.Paths {
		if _, err := sandbox.NormalizeRel(rel); err != nil {
			return err
		}
		if len(rel) > 4096 || seen[rel] || path.Dir(rel) != path.Dir(op.Paths[0]) {
			return bad
		}
		seen[rel] = true
		if op.Action == "move" || op.Action == "copy" {
			if op.Destination == rel || strings.HasPrefix(op.Destination, rel+"/") {
				return bad
			}
		}
	}
	return nil
}

// Each selected item has its own outcome. A failure never rolls back a
// different user's write, and a destination is never overwritten.
func Manage(dir string, op sandbox.FileOperation, limit int64) ([]sandbox.FileOutcome, error) {
	return manage(dir, op, limit, View{})
}

func manage(dir string, op sandbox.FileOperation, limit int64, view View) ([]sandbox.FileOutcome, error) {
	if err := ValidateOperation(op); err != nil {
		return nil, err
	}
	result := make([]sandbox.FileOutcome, 0, len(op.Paths))
	for _, rel := range op.Paths {
		outcome := sandbox.FileOutcome{Path: rel}
		err := manageOne(dir, rel, op, &limit, view)
		var apiErr *sandbox.Error
		switch {
		case err == nil:
		case errors.Is(err, fs.ErrExist):
			outcome.Error = "exists"
		case errors.Is(err, fs.ErrNotExist):
			outcome.Error = "not_found"
		case errors.Is(err, fs.ErrPermission):
			outcome.Error = "forbidden"
		case errors.As(err, &apiErr):
			outcome.Error = apiErr.Code
		default:
			outcome.Error = "failed"
		}
		result = append(result, outcome)
	}
	return result, nil
}

func manageOne(dir, rel string, op sandbox.FileOperation, left *int64, view View) error {
	if op.Action == "delete" {
		return Remove(dir, rel)
	}
	parent, name, err := fileParent(view.Base(dir, rel), rel, false)
	if err != nil {
		return err
	}
	defer parent.Close()
	switch op.Action {
	case "mkdir":
		return parent.Mkdir(name, 0750)
	case "create":
		return publishCopy(parent, name, func(tmp string) error { return copyToNew(parent, tmp, bytes.NewReader(nil), 0640, left) })

	}
	info, err := parent.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return sandbox.BadRequest("expected a regular file or directory")
	}
	if op.Action == "rename" {
		return renameNew(parent, name, parent, op.Destination)
	}
	dest, base, err := fileParent(dir, path.Join(op.Destination, name), false)
	if err != nil {
		return err
	}
	defer dest.Close()
	if op.Action == "move" {
		return renameNew(parent, name, dest, base)
	}
	return publishCopy(dest, base, func(tmp string) error {
		return copyEntry(parent, name, dest, tmp, left, 0)
	})
}

// Stage in the destination directory. A partial directory tree is never
// published as a completed copy, even when an inner file is unreadable.
func publishCopy(dst *os.Root, name string, build func(string) error) error {
	if _, err := dst.Lstat(name); err == nil {
		return fs.ErrExist
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp := ".copy-" + rand.Text()
	if err := build(tmp); err != nil {
		return err
	}
	if err := renameNew(dst, tmp, dst, name); err != nil {
		_ = dst.RemoveAll(tmp)
		return err
	}
	return nil
}

func copyToNew(dst *os.Root, name string, r io.Reader, mode fs.FileMode, left *int64) error {
	f, err := dst.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode.Perm())
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, *left+1))
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if n > *left {
		err = sandbox.TooLarge("copy exceeds workspace upload limit")
	}
	if err != nil {
		_ = dst.Remove(name)
		return err
	}
	*left -= n
	return nil
}

func copyEntry(src *os.Root, name string, dst *os.Root, to string, left *int64, depth int) (err error) {
	info, err := src.Lstat(name)
	if err != nil {
		return err
	}
	if info.Mode().IsRegular() {
		f, err := openChild(src, name, os.O_RDONLY|nonblock)
		if err != nil {
			return err
		}
		defer f.Close()
		file, err := f.Stat()
		if err != nil {
			return err
		}
		if !file.Mode().IsRegular() || !NoOtherLinks(f, file) {
			return fs.ErrPermission
		}
		if file.Size() > *left {
			return sandbox.TooLarge("copy exceeds workspace upload limit")
		}
		return copyToNew(dst, to, f, file.Mode()|0600, left)
	}
	if !info.IsDir() || depth >= 128 {
		return sandbox.BadRequest("unsupported directory entry")
	}
	from, err := childDir(src, name)
	if err != nil {
		return err
	}
	defer from.Close()
	listing, err := from.Open(".")
	if err != nil {
		return err
	}
	defer listing.Close()
	if err = dst.Mkdir(to, 0750); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = dst.RemoveAll(to)
		}
	}()
	target, err := childDir(dst, to)
	if err != nil {
		return err
	}
	defer target.Close()
	for {
		names, readErr := listing.Readdirnames(128)
		for _, part := range names {
			if _, e := sandbox.NormalizeRel(part); e != nil {
				return e
			}
			if err = copyEntry(from, part, target, part, left, depth+1); err != nil {
				return err
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

// CreateUpload publishes only complete uploads, without replacing an
// existing name. The caller already applied the effective gateway budget.
func CreateUpload(dir, rel string, body io.Reader, limit int64) error {
	parent, name, err := fileParent(dir, rel, false)
	if err != nil {
		return err
	}
	defer parent.Close()
	err = publishCopy(parent, name, func(tmp string) error {
		return copyToNew(parent, tmp, body, 0640, &limit)
	})
	if errors.Is(err, fs.ErrExist) {
		return sandbox.Conflict("exists", "destination already exists")
	}
	return err
}
