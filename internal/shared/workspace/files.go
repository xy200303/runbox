package workspace

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"time"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// WritePath streams into a temporary file in the requested parent directory.
func WritePath(dir, rel string, reader io.Reader, limit int64, restricted bool) (bool, error) {
	root, name, err := fileParent(dir, rel, true)
	if err != nil {
		return false, err
	}
	defer root.Close()
	info, err := fileInfo(root, name, true)
	if err != nil {
		return false, err
	}
	return info == nil, storeFile(root, name, reader, limit, info, restricted)
}

// Validate access to whichever regular file is currently at the destination.
// The caller decides write ordering. A concurrent replacement does not turn
// this operation into a compare-and-swap.
func checkWritable(root *os.Root, name string, dst *os.File, restricted bool) error {
	f, err := openChild(root, name, os.O_WRONLY|nonblock)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return sandbox.BadRequest("path must be a regular file")
	}
	if restricted && !NoOtherLinks(f, info) {
		return sandbox.Forbidden("multiple hard links not allowed")
	}
	if dst != nil {
		return preservePermissions(f, dst, info.Mode().Perm())
	}
	return nil
}

// Create and commit relative to the same directory under the workspace UID.
func storeFile(root *os.Root, name string, reader io.Reader, limit int64, existing fs.FileInfo, restricted bool) error {
	if existing != nil {
		if err := checkWritable(root, name, nil, restricted); err != nil {
			return err
		}
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	tmp := ".upload-" + hex.EncodeToString(nonce[:])
	mode := fs.FileMode(0640)
	if existing != nil {
		mode = 0600
	}
	file, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	written, err := io.Copy(file, io.LimitReader(reader, limit+1))
	if err == nil && written > limit {
		err = sandbox.TooLarge(fmt.Sprintf("file exceeds the %d byte upload limit", limit))
	}
	if err == nil {
		var current fs.FileInfo
		current, err = fileInfo(root, name, true)
		if err == nil && current != nil {
			err = checkWritable(root, name, file, restricted)
		}
	}
	// Verify our private staging file, never the version of the destination.
	if err == nil {
		staged, statErr := file.Stat()
		named, nameErr := root.Lstat(tmp)
		if statErr != nil || nameErr != nil || !os.SameFile(staged, named) || (restricted && !NoOtherLinks(file, staged)) {
			err = sandbox.Forbidden("invalid staging file")
		}
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return root.Rename(tmp, name)
}

// OpenRegular checks the opened descriptor as well as the directory entry.
func OpenRegular(dir, rel string) (*os.File, error) {
	root, name, err := fileParent(dir, rel, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	_, err = fileInfo(root, name, false)
	if err != nil {
		return nil, err
	}
	file, err := openChild(root, name, os.O_RDONLY|nonblock)
	if err != nil {
		return nil, err
	}
	current, err := file.Stat()
	if err != nil || !current.Mode().IsRegular() {
		file.Close()
		return nil, sandbox.NotFound("file not found")
	}
	return file, nil
}

// List returns one directory level of the workspace.
func List(workspace, relPath string) ([]sandbox.ListEntry, error) {
	cleanPath := "."
	if relPath != "" {
		normalized, err := sandbox.NormalizeRel(relPath)
		if err != nil {
			return nil, err
		}
		cleanPath = normalized
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	folder, err := childDir(root, cleanPath)
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	entries, err := fs.ReadDir(folder.FS(), ".")
	if err != nil {
		return nil, err
	}
	result := make([]sandbox.ListEntry, 0, len(entries))
	for _, entry := range entries {
		entryInfo, err := folder.Lstat(entry.Name())
		if err != nil {
			continue
		}
		if ManagedMetadata(entry.Name(), entryInfo) {
			continue
		}
		rel := entry.Name()
		if cleanPath != "." {
			rel = path.Join(cleanPath, entry.Name())
		}
		result = append(result, sandbox.ListEntry{
			Name:     entry.Name(),
			Path:     rel,
			Size:     entryInfo.Size(),
			IsDir:    entryInfo.IsDir(),
			Modified: entryInfo.ModTime().UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result, nil
}

// Remove deletes one workspace path.
func Remove(dir, rel string) error {
	root, name, err := fileParent(dir, rel, false)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if info.IsDir() {
		child, err := childDir(root, name)
		if err != nil {
			return err
		}
		child.Close()
		return root.RemoveAll(name)
	}
	if !info.Mode().IsRegular() {
		return sandbox.BadRequest("expected a regular file or directory")
	}
	return root.Remove(name)
}
