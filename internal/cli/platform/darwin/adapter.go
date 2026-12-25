//go:build darwin

// Package darwin implements Runbox host integration for macOS (launchd +
// Docker Desktop / OrbStack / Colima socket discovery).
package darwin

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/xy200303/runbox/internal/cli/platform/shared"
)

const launchdLabel = "dev.xyun.runboxd"

type Adapter struct{}

func New() *Adapter { return &Adapter{} }

func isRoot() bool { return os.Geteuid() == 0 }

func userHome() string {
	if sudoUser := os.Getenv("SUDO_USER"); sudoUser != "" && isRoot() {
		cand := filepath.Join("/Users", sudoUser)
		if st, err := os.Stat(cand); err == nil && st.IsDir() {
			return cand
		}
	}
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return h
	}
	return "/Users/Shared"
}

func (*Adapter) OSName() string                { return "macOS" }
func (*Adapter) ServiceBackend() string        { return "launchd" }
func (*Adapter) UsesVMContainerBridge() bool   { return true }
func (*Adapter) DefaultPoolSocketRoot() string { return filepath.Join(os.TempDir(), "runbox-pods") }

func (*Adapter) DefaultEnvFile() string {
	if isRoot() {
		return "/etc/runbox/runboxd.env"
	}
	return filepath.Join(userHome(), "Library", "Application Support", "Runbox", "runboxd.env")
}

func (*Adapter) DefaultRootDir() string {
	if isRoot() {
		return "/var/lib/runbox"
	}
	return filepath.Join(userHome(), "Library", "Application Support", "Runbox")
}

func (*Adapter) DefaultLogFile() string {
	if isRoot() {
		return "/Library/Logs/Runbox/runboxd.log"
	}
	return filepath.Join(userHome(), "Library", "Logs", "Runbox", "runboxd.log")
}

func (*Adapter) DefaultDockerDaemonJSON() string {
	return filepath.Join(userHome(), ".docker", "daemon.json")
}

func (*Adapter) DefaultDockerEndpoint() string {
	home := userHome()
	candidates := []string{
		"/var/run/docker.sock",
		filepath.Join(home, ".docker", "run", "docker.sock"),
		filepath.Join(home, ".orbstack", "run", "docker.sock"),
		filepath.Join(home, ".colima", "default", "docker.sock"),
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return "/var/run/docker.sock"
}

func plistPath() (domain string, path string) {
	if isRoot() {
		return "system", "/Library/LaunchDaemons/" + launchdLabel + ".plist"
	}
	return "gui/" + strconv.Itoa(os.Getuid()), filepath.Join(userHome(), "Library", "LaunchAgents", launchdLabel+".plist")
}

func (a *Adapter) ensurePlist(envFile string) (string, string, error) {
	daemonBin, err := shared.ResolveSiblingDaemon("runboxd", "/usr/local/bin/runboxd", "/opt/homebrew/bin/runboxd")
	if err != nil {
		return "", "", err
	}
	if strings.TrimSpace(envFile) == "" {
		envFile = a.DefaultEnvFile()
	}
	logFile := a.DefaultLogFile()
	if err := os.MkdirAll(filepath.Dir(logFile), 0o755); err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(a.DefaultRootDir(), 0o755); err != nil {
		return "", "", err
	}
	domain, path := plistPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", "", err
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>--env-file</string>
    <string>%s</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>StandardOutPath</key>
  <string>%s</string>
  <key>StandardErrorPath</key>
  <string>%s</string>
</dict>
</plist>
`, launchdLabel, xmlEscape(daemonBin), xmlEscape(envFile), xmlEscape(logFile), xmlEscape(logFile))

	mode := os.FileMode(0o644)
	if err := os.WriteFile(path, []byte(plist), mode); err != nil {
		return "", "", err
	}
	return domain, path, nil
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}

func (a *Adapter) ServiceControl(action, envFile string, stdout io.Writer) error {
	if _, err := exec.LookPath("launchctl"); err != nil {
		return fmt.Errorf("launchctl not found on PATH")
	}
	domain, path := plistPath()
	serviceTarget := domain + "/" + launchdLabel

	switch action {
	case "stop":
		_ = exec.Command("launchctl", "bootout", domain, path).Run()
		_ = exec.Command("launchctl", "bootout", serviceTarget).Run()
		fmt.Fprintf(stdout, "Stopped %s (%s).\n", launchdLabel, domain)
		return nil
	case "start", "restart":
		var err error
		domain, path, err = a.ensurePlist(envFile)
		if err != nil {
			return err
		}
		serviceTarget = domain + "/" + launchdLabel
		if action == "restart" {
			_ = exec.Command("launchctl", "bootout", domain, path).Run()
			_ = exec.Command("launchctl", "bootout", serviceTarget).Run()
		}
		if out, bErr := exec.Command("launchctl", "bootstrap", domain, path).CombinedOutput(); bErr != nil {
			// If already bootstrapped, kickstart -k restarts it cleanly.
			if kOut, kErr := exec.Command("launchctl", "kickstart", "-k", serviceTarget).CombinedOutput(); kErr != nil {
				return fmt.Errorf("launchctl start %s: %v (%s / %s)", serviceTarget, kErr, strings.TrimSpace(string(out)), strings.TrimSpace(string(kOut)))
			}
		} else {
			_ = exec.Command("launchctl", "kickstart", "-k", serviceTarget).Run()
		}
		fmt.Fprintf(stdout, "runboxd (%s) %sed.\n", launchdLabel, strings.TrimSuffix(action, "e"))
		return nil
	default:
		return fmt.Errorf("unsupported service action %q", action)
	}
}

func (a *Adapter) StreamLogs(lines int, follow bool, _ string, stdout io.Writer) error {
	logPath := a.DefaultLogFile()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return shared.TailFile(ctx, logPath, lines, follow, stdout)
}

func (*Adapter) ReloadDocker(stdout io.Writer) {
	fmt.Fprintln(stdout, "Updated ~/.docker/daemon.json. Restart Docker Desktop / OrbStack / Colima to apply new registry-mirrors.")
}

func (*Adapter) ReleaseAssetName(ver, goarch string) (string, string, error) {
	v := strings.TrimPrefix(strings.TrimSpace(ver), "v")
	switch goarch {
	case "amd64", "arm64":
		return fmt.Sprintf("runbox_%s_darwin_%s.tar.gz", v, goarch), "targz", nil
	default:
		return "", "", fmt.Errorf("unsupported macOS architecture %q", goarch)
	}
}

func (*Adapter) InstallPackage(pkgPath, format, _ string, stdout io.Writer) error {
	if format != "targz" {
		return fmt.Errorf("unexpected macOS package format %q", format)
	}
	targetDir := shared.InstallBinDir("/usr/local/bin")
	if err := shared.ExtractTarGzBinaries(pkgPath, targetDir, map[string]bool{"runbox": true, "runboxd": true}); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Installed updated runbox & runboxd into %s\n", targetDir)
	return nil
}
