// Package shared provides OS-neutral helpers shared by platform adapters.
package shared

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// ResolveSiblingDaemon locates runboxd (or runboxd.exe) next to the running
// runbox CLI binary, falling back to fallbackPaths and PATH lookup.
func ResolveSiblingDaemon(binName string, fallbackPaths ...string) (string, error) {
	if self, err := os.Executable(); err == nil && self != "" {
		if resolved, rErr := filepath.EvalSymlinks(self); rErr == nil {
			self = resolved
		}
		cand := filepath.Join(filepath.Dir(self), binName)
		if st, sErr := os.Stat(cand); sErr == nil && !st.IsDir() {
			return cand, nil
		}
	}
	for _, fb := range fallbackPaths {
		if st, err := os.Stat(fb); err == nil && !st.IsDir() {
			return fb, nil
		}
	}
	if p, err := exec.LookPath(binName); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("cannot locate %s binary", binName)
}

// InstallBinDir returns the directory containing the running runbox executable,
// or defaultDir if os.Executable() is inside a temporary test directory.
func InstallBinDir(defaultDir string) string {
	if self, err := os.Executable(); err == nil && self != "" {
		if resolved, rErr := filepath.EvalSymlinks(self); rErr == nil {
			self = resolved
		}
		dir := filepath.Dir(self)
		if st, sErr := os.Stat(filepath.Join(dir, filepath.Base(self))); sErr == nil && !st.IsDir() {
			return dir
		}
	}
	return defaultDir
}

// TailFile prints the last n lines of logPath and optionally follows new bytes.
func TailFile(ctx context.Context, logPath string, lines int, follow bool, stdout io.Writer) error {
	f, err := os.Open(logPath)
	if err != nil {
		return err
	}
	defer f.Close()

	if lines <= 0 {
		lines = 100
	}
	var ring []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 2<<20)
	for sc.Scan() {
		ring = append(ring, sc.Text())
		if len(ring) > lines*2 {
			ring = append([]string(nil), ring[len(ring)-lines:]...)
		}
	}
	if len(ring) > lines {
		ring = ring[len(ring)-lines:]
	}
	for _, line := range ring {
		_, _ = io.WriteString(stdout, line+"\n")
	}
	if !follow {
		return nil
	}

	offset, _ := f.Seek(0, io.SeekEnd)
	buf := make([]byte, 16<<10)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			st, sErr := os.Stat(logPath)
			if sErr != nil {
				continue
			}
			if st.Size() < offset {
				_ = f.Close()
				nf, oErr := os.Open(logPath)
				if oErr != nil {
					continue
				}
				f = nf
				offset = 0
			}
			if st.Size() == offset {
				continue
			}
			if _, err := f.Seek(offset, io.SeekStart); err != nil {
				continue
			}
			for {
				n, rErr := f.Read(buf)
				if n > 0 {
					offset += int64(n)
					_, _ = stdout.Write(buf[:n])
				}
				if rErr != nil {
					break
				}
			}
		}
	}
}

// ExtractTarGzBinaries extracts named binaries (e.g. "runbox", "runboxd") from
// a .tar.gz archive and atomically swaps them into targetDir.
func ExtractTarGzBinaries(archivePath, targetDir string, wantNames map[string]bool) error {
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return err
	}
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	found := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		base := filepath.Base(hdr.Name)
		if !wantNames[base] {
			continue
		}
		tmp := filepath.Join(targetDir, "."+base+".new")
		out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, io.LimitReader(tr, 256<<20)); err != nil {
			_ = out.Close()
			_ = os.Remove(tmp)
			return err
		}
		_ = out.Close()
		dest := filepath.Join(targetDir, base)
		if err := os.Rename(tmp, dest); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		found++
	}
	if found == 0 {
		return fmt.Errorf("archive %s did not contain expected Runbox binaries", archivePath)
	}
	return nil
}

// ExtractZipBinariesWindows extracts named binaries (e.g. "runbox.exe", "runboxd.exe")
// from a .zip archive into targetDir, renaming any currently executing .exe to .exe.old
// first so self-upgrade succeeds while runbox.exe is running.
func ExtractZipBinariesWindows(archivePath, targetDir string, wantNames map[string]bool) error {
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return err
	}
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer zr.Close()
	found := 0
	for _, zf := range zr.File {
		if zf.FileInfo().IsDir() {
			continue
		}
		base := filepath.Base(zf.Name)
		if !wantNames[base] {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		tmp := filepath.Join(targetDir, base+".new")
		out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			_ = rc.Close()
			return err
		}
		_, copyErr := io.Copy(out, io.LimitReader(rc, 256<<20))
		_ = out.Close()
		_ = rc.Close()
		if copyErr != nil {
			_ = os.Remove(tmp)
			return copyErr
		}

		dest := filepath.Join(targetDir, base)
		oldBackup := dest + ".old"
		_ = os.Remove(oldBackup)
		if _, sErr := os.Stat(dest); sErr == nil {
			// On Windows, renaming a running executable succeeds even while open;
			// direct overwrite would fail with ERROR_SHARING_VIOLATION.
			_ = os.Rename(dest, oldBackup)
		}
		if err := os.Rename(tmp, dest); err != nil {
			// Restore backup if swap failed.
			_ = os.Rename(oldBackup, dest)
			_ = os.Remove(tmp)
			return err
		}
		_ = os.Remove(oldBackup)
		found++
	}
	if found == 0 {
		return fmt.Errorf("zip archive %s did not contain expected Runbox binaries", archivePath)
	}
	return nil
}
