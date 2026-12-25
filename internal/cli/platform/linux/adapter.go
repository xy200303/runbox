//go:build linux

// Package linux implements Runbox host integration for systemd-based Linux servers.
package linux

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

type Adapter struct{}

func New() *Adapter { return &Adapter{} }

func (*Adapter) OSName() string                  { return "Linux" }
func (*Adapter) ServiceBackend() string          { return "systemd" }
func (*Adapter) DefaultEnvFile() string          { return "/etc/runbox/runboxd.env" }
func (*Adapter) DefaultRootDir() string          { return "/var/lib/runbox" }
func (*Adapter) DefaultLogFile() string          { return "" }
func (*Adapter) DefaultPoolSocketRoot() string   { return "/run/runbox/pods" }
func (*Adapter) DefaultDockerDaemonJSON() string { return "/etc/docker/daemon.json" }
func (*Adapter) DefaultDockerEndpoint() string   { return "/var/run/docker.sock" }
func (*Adapter) UsesVMContainerBridge() bool     { return false }

func (*Adapter) ServiceControl(action, _ string, stdout io.Writer) error {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return errors.New("systemctl not found on PATH; run 'runboxd' directly in non-systemd environments")
	}
	cmd := exec.Command("systemctl", action, "runboxd.service")
	cmd.Stdout = stdout
	cmd.Stderr = stdout
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("systemctl %s runboxd.service: %w", action, err)
	}
	fmt.Fprintf(stdout, "runboxd.service %sed.\n", strings.TrimSuffix(action, "e"))
	return nil
}

func (*Adapter) StreamLogs(lines int, follow bool, _ string, stdout io.Writer) error {
	if _, err := exec.LookPath("journalctl"); err != nil {
		return errors.New("journalctl not found on PATH")
	}
	jArgs := []string{"-u", "runboxd.service", "-n", strconv.Itoa(lines)}
	if follow {
		jArgs = append(jArgs, "-f")
	} else {
		jArgs = append(jArgs, "--no-pager")
	}
	cmd := exec.Command("journalctl", jArgs...)
	cmd.Stdout = stdout
	cmd.Stderr = stdout
	cmd.Stdin = os.Stdin
	return cmd.Run()
}

func (*Adapter) ReloadDocker(stdout io.Writer) {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return
	}
	if err := exec.Command("systemctl", "reload", "docker").Run(); err == nil {
		fmt.Fprintln(stdout, "Reloaded docker.service.")
		return
	}
	if err := exec.Command("systemctl", "restart", "docker").Run(); err == nil {
		fmt.Fprintln(stdout, "Restarted docker.service.")
	}
}

func (*Adapter) ReleaseAssetName(ver, goarch string) (string, string, error) {
	v := strings.TrimPrefix(strings.TrimSpace(ver), "v")
	var debArch, rpmArch string
	switch goarch {
	case "amd64":
		debArch, rpmArch = "amd64", "x86_64"
	case "arm64":
		debArch, rpmArch = "arm64", "aarch64"
	default:
		return "", "", fmt.Errorf("unsupported Linux architecture %q", goarch)
	}
	if _, err := exec.LookPath("apt-get"); err == nil {
		if _, sErr := os.Stat("/etc/debian_version"); sErr == nil {
			return fmt.Sprintf("runbox_%s_%s.deb", v, debArch), "deb", nil
		}
	}
	if _, err := exec.LookPath("dnf"); err == nil {
		return fmt.Sprintf("runbox-%s-1.%s.rpm", v, rpmArch), "rpm", nil
	}
	if _, err := exec.LookPath("yum"); err == nil {
		return fmt.Sprintf("runbox-%s-1.%s.rpm", v, rpmArch), "rpm", nil
	}
	return "", "", errors.New("unsupported Linux package manager (expected apt-get, dnf, or yum)")
}

func (*Adapter) InstallPackage(pkgPath, format, _ string, stdout io.Writer) error {
	var cmd *exec.Cmd
	switch format {
	case "deb":
		cmd = exec.Command(
			"apt-get", "install", "-y",
			"-o", "Dpkg::Options::=--force-confdef",
			"-o", "Dpkg::Options::=--force-confold",
			pkgPath,
		)
		cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive", "RUNBOX_SKIP_POSTINST_START=1")
	case "rpm":
		if _, err := exec.LookPath("dnf"); err == nil {
			cmd = exec.Command("dnf", "install", "-y", pkgPath)
		} else {
			cmd = exec.Command("yum", "localinstall", "-y", pkgPath)
		}
		cmd.Env = append(os.Environ(), "RUNBOX_SKIP_POSTINST_START=1")
	default:
		return fmt.Errorf("unsupported Linux package format %q", format)
	}
	cmd.Stdout = stdout
	cmd.Stderr = stdout
	return cmd.Run()
}
