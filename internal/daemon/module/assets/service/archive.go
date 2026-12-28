package service

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/xy200303/runbox/internal/shared/workspace"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// Build a private tree first. Publish only when paths, expanded bytes and CRCs pass.
func extract(ctx context.Context, root, archive, dest string, limit int64) error {
	if err := checkName(dest); err != nil {
		return err
	}
	src, err := workspace.OpenRegular(root, archive)
	if err != nil {
		return err
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil {
		return err
	}
	z, err := zip.NewReader(src, st.Size())
	if err != nil {
		return sandbox.BadRequest("invalid ZIP archive")
	}
	tmp, err := os.MkdirTemp(filepath.Dir(root), "unpack-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for _, e := range z.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := strings.TrimSuffix(e.Name, "/")
		if err := checkName(name); err != nil {
			return err
		}
		if !(e.Mode().IsRegular() || e.Mode().IsDir()) {
			return sandbox.BadRequest("links and special files are not allowed in ZIP archives")
		}
		target := filepath.Join(tmp, filepath.FromSlash(name))
		if e.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0750); err != nil {
				return err
			}
			continue
		}
		if e.UncompressedSize64 > uint64(limit) {
			return sandbox.TooLarge("expanded ZIP exceeds upload limit")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0750); err != nil {
			return err
		}
		mode := os.FileMode(0640)
		if e.Mode()&0111 != 0 {
			mode = 0750
		}
		file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return sandbox.BadRequest("invalid or duplicate ZIP entry")
		}
		in, err := e.Open()
		if err != nil {
			file.Close()
			return sandbox.BadRequest("invalid ZIP member")
		}
		n, err := io.Copy(file, io.LimitReader(in, limit+1))
		if err = errors.Join(err, in.Close(), file.Close()); err != nil {
			return sandbox.BadRequest("could not extract ZIP member")
		}
		limit -= n
		if limit < 0 {
			return sandbox.TooLarge("expanded ZIP exceeds upload limit")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return workspace.PublishDirectory(root, dest, tmp)
}
