// Package platform provides a unified cross-platform facade backed by dedicated
// per-OS adapter packages under internal/platform/{linux,darwin,windows}.
package platform

import (
	"bufio"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Adapter defines all OS-specific host paths, Docker endpoints, background
// service operations, log streaming and self-upgrade package installers.
type Adapter interface {
	OSName() string
	ServiceBackend() string
	DefaultEnvFile() string
	DefaultRootDir() string
	DefaultLogFile() string
	DefaultPoolSocketRoot() string
	DefaultDockerDaemonJSON() string
	DefaultDockerEndpoint() string
	UsesVMContainerBridge() bool

	ServiceControl(action, envFile string, stdout io.Writer) error
	StreamLogs(lines int, follow bool, envFile string, stdout io.Writer) error
	ReloadDocker(stdout io.Writer)
	ReleaseAssetName(ver, goarch string) (fileName string, format string, err error)
	InstallPackage(pkgPath, format, envFile string, stdout io.Writer) error
}

// Current returns the active OS platform adapter.
func Current() Adapter {
	return currentAdapter
}

// TailLogFile prints the last n lines of logPath and optionally follows live writes.
// Used by macOS (launchd) and Windows (Windows Service) log commands.
func TailLogFile(ctx context.Context, logPath string, lines int, follow bool, stdout io.Writer) error {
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
				// Log rotated.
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

// LoadEnvFileIntoProcess populates unset process environment variables from path
// so launchd (macOS) and Windows Service daemons read runboxd.env directly.
func LoadEnvFileIntoProcess(path string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if k != "" && os.Getenv(k) == "" && v != "" {
			_ = os.Setenv(k, v)
		}
	}
	return sc.Err()
}
