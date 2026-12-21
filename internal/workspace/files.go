package workspace

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/xy200303/runbox/sdk/go"
)

// SaveFile writes an upload into files/. The destination name is flattened to
// one path segment; content is copied through a limit reader so an oversized
// body cannot fill the disk.
func SaveFile(workspace string, uid int, name string, reader io.Reader, limit int64) (string, error) {
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return "", err
	}
	defer root.Close()
	files, err := root.OpenRoot(sandbox.KindFiles)
	if err != nil {
		return "", err
	}
	defer files.Close()
	name = sandbox.SanitizeFileName(name)
	if err := storeFile(files, name, reader, limit, 0o640, uid); err != nil {
		return "", err
	}
	return path.Join(sandbox.KindFiles, name), nil
}

// Use the open directory for both temporary and final names. Change owner
// and mode on the open descriptor before publishing a complete file.
func storeFile(root *os.Root, name string, reader io.Reader, limit int64, mode fs.FileMode, uid int) error {
	var nonce [16]byte
	rand.Read(nonce[:])
	tmp := ".upload-" + hex.EncodeToString(nonce[:])
	file, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	written, err := io.Copy(file, io.LimitReader(reader, limit+1))
	if err == nil && written > limit {
		err = sandbox.TooLarge(fmt.Sprintf("file exceeds the %d byte upload limit", limit))
	}
	if err == nil && uid > 0 {
		err = file.Chown(uid, uid)
	}
	if err == nil {
		err = file.Chmod(mode)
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

// OpenPath serves a file by workspace-relative path, which is what an agent
// sees when it runs `ls` in the sandbox.
func OpenPath(workspace, relPath string) (io.ReadCloser, string, error) {
	rel, err := resolvedPath(workspace, relPath)
	if err != nil {
		return nil, "", err
	}
	file, err := openRegular(workspace, rel)
	if err != nil {
		return nil, "", err
	}
	return file, filepath.Base(rel), nil
}

func openRegular(dir, rel string) (*os.File, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, sandbox.NotFound("workspace not found")
	}
	defer root.Close()
	info, err := root.Lstat(rel)
	if err != nil || !info.Mode().IsRegular() {
		return nil, sandbox.NotFound("file not found")
	}
	file, err := root.OpenFile(rel, os.O_RDONLY|nonblock, 0)
	if err != nil {
		return nil, sandbox.NotFound("file not found")
	}
	current, err := file.Stat()
	if err != nil || !os.SameFile(info, current) {
		file.Close()
		return nil, sandbox.NotFound("file not found")
	}
	return file, nil
}

// List returns one directory level of the workspace.
func List(workspace, relPath string) ([]sandbox.ListEntry, error) {
	cleanPath := "."
	if strings.TrimSpace(relPath) != "" {
		normalized, err := sandbox.NormalizeRel(relPath)
		if err != nil {
			return nil, err
		}
		cleanPath = normalized
	}
	rel, err := resolvedPath(workspace, cleanPath)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, sandbox.NotFound("workspace not found")
	}
	defer root.Close()
	info, err := root.Stat(rel)
	if err != nil {
		return nil, sandbox.NotFound("directory not found")
	}
	if !info.IsDir() {
		return nil, sandbox.BadRequest("path is not a directory")
	}
	entries, err := fs.ReadDir(root.FS(), rel)
	if err != nil {
		return nil, sandbox.Internal("read directory: " + err.Error())
	}
	result := make([]sandbox.ListEntry, 0, len(entries))
	for _, entry := range entries {
		entryInfo, err := entry.Info()
		if err != nil {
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

// Remove deletes one workspace path. It is the escape hatch for a workspace
// that is over quota: no command can run, so the caller frees space directly.
func Remove(workspace, relPath string) error {
	if strings.TrimSpace(relPath) == "" {
		return sandbox.BadRequest("path is required")
	}
	rel, err := resolvedPath(workspace, relPath)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return sandbox.NotFound("workspace not found")
	}
	defer root.Close()
	info, err := root.Lstat(rel)
	if err != nil {
		return sandbox.NotFound("path not found: " + relPath)
	}
	if info.IsDir() {
		if rel == "." {
			return sandbox.BadRequest("use DELETE /v1/workspace to remove the whole workspace")
		}
		if err := root.RemoveAll(rel); err != nil {
			return sandbox.Internal("remove path: " + err.Error())
		}
		return nil
	}
	if err := root.Remove(rel); err != nil {
		return sandbox.Internal("remove path: " + err.Error())
	}
	return nil
}
