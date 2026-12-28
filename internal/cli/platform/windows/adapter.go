//go:build windows

// Package windows implements Runbox host integration for Windows (native
// RunboxDaemon Windows Service via golang.org/x/sys/windows/svc/mgr, detached
// per-user installs, Docker Desktop named pipe and hot-swap .zip self-upgrade).
package windows

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"github.com/xy200303/runbox/internal/cli/platform/shared"
	"github.com/xy200303/runbox/internal/shared/config"
)

const ServiceName = "RunboxDaemon"

type Adapter struct {
	installDir string
}

func New() *Adapter {
	return &Adapter{installDir: shared.InstallBinDir(defaultInstallDir())}
}

func (a *Adapter) userInstall() bool {
	local := os.Getenv("LOCALAPPDATA")
	return local != "" && strings.EqualFold(a.installDir, filepath.Join(local, "Programs", "Runbox"))
}

func (a *Adapter) DefaultRootDir() string {
	if a.userInstall() {
		return filepath.Join(os.Getenv("LOCALAPPDATA"), "Runbox")
	}
	pd := os.Getenv("ProgramData")
	if pd == "" {
		pd = `C:\ProgramData`
	}
	return filepath.Join(pd, "Runbox")
}

func (*Adapter) OSName() string { return "Windows" }
func (a *Adapter) ServiceBackend() string {
	if a.userInstall() {
		return "user-process"
	}
	return "winsvc"
}
func (*Adapter) UsesVMContainerBridge() bool   { return true }
func (*Adapter) DefaultDockerEndpoint() string { return "//./pipe/docker_engine" }

func (a *Adapter) DefaultEnvFile() string {
	return filepath.Join(a.DefaultRootDir(), "runboxd.env")
}

func (a *Adapter) DefaultLogFile() string {
	return filepath.Join(a.DefaultRootDir(), "logs", "runboxd.log")
}

func (*Adapter) DefaultPoolSocketRoot() string {
	return filepath.Join(os.TempDir(), "runbox-pods")
}

func (*Adapter) DefaultDockerDaemonJSON() string {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return filepath.Join(h, ".docker", "daemon.json")
	}
	return `C:\ProgramData\Docker\config\daemon.json`
}

func defaultInstallDir() string {
	pf := os.Getenv("ProgramFiles")
	if pf == "" {
		pf = `C:\Program Files`
	}
	return filepath.Join(pf, "Runbox")
}

func pidFilePath(envFile string) string {
	return filepath.Join(filepath.Dir(envFile), "runboxd.pid")
}

// mgr.Connect and mgr.OpenService request full control. Existing services
// need only the rights used by the selected operation.
func openRunboxService(action string) (*mgr.Service, error) {
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return nil, fmt.Errorf("connect Windows Service Manager: %w", err)
	}
	defer windows.CloseServiceHandle(manager)
	access := uint32(windows.SERVICE_QUERY_STATUS)
	if action == "stop" || action == "restart" {
		access |= windows.SERVICE_STOP
	}
	if action == "start" || action == "restart" {
		access |= windows.SERVICE_START | windows.SERVICE_QUERY_CONFIG | windows.SERVICE_CHANGE_CONFIG
	}
	name, err := windows.UTF16PtrFromString(ServiceName)
	if err != nil {
		return nil, err
	}
	handle, err := windows.OpenService(manager, name, access)
	if err != nil {
		return nil, fmt.Errorf("open Windows service %s: %w", ServiceName, err)
	}
	return &mgr.Service{Name: ServiceName, Handle: handle}, nil
}

func (a *Adapter) ServiceControl(action, envFile string, stdout io.Writer) error {
	if strings.TrimSpace(envFile) == "" {
		envFile = a.DefaultEnvFile()
	}
	envFile, err := filepath.Abs(envFile)
	if err != nil {
		return err
	}
	logFile := a.DefaultLogFile()
	if err := os.MkdirAll(filepath.Dir(logFile), 0o755); err != nil {
		return err
	}
	if a.userInstall() {
		return a.userModeProcessControl(action, envFile, logFile, stdout)
	}

	switch action {
	case "stop":
		s, oErr := openRunboxService(action)
		if errors.Is(oErr, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return nil
		}
		if oErr != nil {
			return oErr
		}
		defer s.Close()
		if err := stopWindowsServiceAndWait(s, serviceStopTimeout(envFile)); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Windows service %s stopped.\n", ServiceName)
		return nil

	case "start", "restart":
		daemonBin := filepath.Join(a.installDir, "runboxd.exe")
		if _, err := os.Stat(daemonBin); err != nil {
			return err
		}
		svcCfg := mgr.Config{
			StartType:   mgr.StartAutomatic,
			DisplayName: "Runbox Sandbox Host Daemon",
			Description: "Manages persistent AI agent workspaces and local Docker sandbox container pools.",
		}
		svcArgs := []string{"--env-file", envFile, "--log-file", logFile}

		s, oErr := openRunboxService(action)
		if errors.Is(oErr, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			h, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CREATE_SERVICE)
			if err != nil {
				return fmt.Errorf("connect Windows Service Manager for registration: %w", err)
			}
			m := &mgr.Mgr{Handle: h}
			defer m.Disconnect()
			s, oErr = m.CreateService(ServiceName, daemonBin, svcCfg, svcArgs...)
			if oErr != nil {
				return fmt.Errorf("register Windows service %s: %w", ServiceName, oErr)
			}
		} else if oErr != nil {
			return oErr
		}
		defer s.Close()
		cfg, err := s.Config()
		if err != nil {
			return fmt.Errorf("read Windows service configuration: %w", err)
		}
		command := windows.ComposeCommandLine(append([]string{daemonBin}, svcArgs...))
		if cfg.BinaryPathName != command || cfg.StartType != mgr.StartAutomatic {
			cfg.BinaryPathName = command
			cfg.StartType = mgr.StartAutomatic
			if err := s.UpdateConfig(cfg); err != nil {
				return fmt.Errorf("update Windows service configuration: %w", err)
			}
		}

		if action == "restart" {
			if err := stopWindowsServiceAndWait(s, serviceStopTimeout(envFile)); err != nil {
				return err
			}
		}
		st, qErr := s.Query()
		if qErr != nil {
			return fmt.Errorf("query Windows service %s: %w", ServiceName, qErr)
		}
		if st.State == svc.Running {
			fmt.Fprintf(stdout, "Windows service %s is already running.\n", ServiceName)
			return nil
		}
		if err := s.Start(); err != nil {
			return fmt.Errorf("start Windows service %s: %w", ServiceName, err)
		}
		fmt.Fprintf(stdout, "Windows service %s %sed.\n", ServiceName, strings.TrimSuffix(action, "e"))
		return nil

	default:
		return fmt.Errorf("unsupported service action %q", action)
	}
}

// Allow HTTP requests to drain before budgeting for container teardown and
// the final SCM transition. A pending configuration change may have reduced
// the timeout since the current daemon started.
func serviceStopTimeout(envFile string) time.Duration {
	drain := config.Defaults().ShutdownTimeout
	settings, _ := config.ReadEnvFile(envFile)
	for _, raw := range []string{settings["RUNBOX_SHUTDOWN_TIMEOUT"], os.Getenv("RUNBOX_SHUTDOWN_TIMEOUT")} {
		if d, err := config.ParseDuration(raw); err == nil && d > drain {
			drain = d
		}
	}
	return drain + 15*time.Second
}

func stopWindowsServiceAndWait(s *mgr.Service, timeout time.Duration) error {
	st, err := s.Query()
	if err != nil {
		return err
	}
	if st.State == svc.Stopped {
		return nil
	}
	if st.State != svc.StopPending {
		if _, err := s.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
			return fmt.Errorf("stop service %s: %w", ServiceName, err)
		}
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		time.Sleep(250 * time.Millisecond)
		st, err = s.Query()
		if err != nil || st.State == svc.Stopped {
			return err
		}
	}
	return fmt.Errorf("timed out after %s waiting for Windows service %s to stop", timeout, ServiceName)
}

// userModeProcessControl allows non-Administrator Windows terminals to manage a
// detached background runboxd.exe process seamlessly.
func (a *Adapter) userModeProcessControl(action, envFile, logFile string, stdout io.Writer) error {
	switch action {
	case "stop":
		if err := stopUserModeProcess(envFile); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "Stopped background runboxd.exe process.")
		return nil
	case "start", "restart":
		_ = stopUserModeProcess(envFile)
		daemonBin, err := shared.ResolveSiblingDaemon("runboxd.exe", filepath.Join(defaultInstallDir(), "runboxd.exe"))
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(logFile), 0o755); err != nil {
			return err
		}
		lf, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return err
		}
		cmd := exec.Command(daemonBin, "--env-file", envFile, "--log-file", logFile)
		cmd.Stdout = lf
		cmd.Stderr = lf
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS,
			HideWindow:    true,
		}
		if err := cmd.Start(); err != nil {
			_ = lf.Close()
			return err
		}
		_ = lf.Close()
		_ = os.WriteFile(pidFilePath(envFile), []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o600)
		fmt.Fprintf(stdout, "Started background runboxd.exe (PID %d).\n", cmd.Process.Pid)
		return nil
	default:
		return fmt.Errorf("unsupported service action %q", action)
	}
}

func stopUserModeProcess(envFile string) error {
	raw, err := os.ReadFile(pidFilePath(envFile))
	if err != nil {
		return nil
	}
	_ = os.Remove(pidFilePath(envFile))
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		return nil
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return nil
	}
	_ = proc.Kill()
	return nil
}

func (a *Adapter) StreamLogs(lines int, follow bool, _ string, stdout io.Writer) error {
	logPath := a.DefaultLogFile()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return shared.TailFile(ctx, logPath, lines, follow, stdout)
}

func (*Adapter) ReloadDocker(stdout io.Writer) {
	dockerDesktop := `C:\Program Files\Docker\Docker\Docker Desktop.exe`
	if _, err := os.Stat(dockerDesktop); err == nil {
		fmt.Fprintln(stdout, "Updated daemon.json. Restart Docker Desktop to apply new registry-mirrors.")
		return
	}
	fmt.Fprintln(stdout, "Updated daemon.json. Restart your Docker daemon to apply new registry-mirrors.")
}

func (*Adapter) ReleaseAssetName(ver, goarch string) (string, string, error) {
	v := strings.TrimPrefix(strings.TrimSpace(ver), "v")
	switch goarch {
	case "amd64", "arm64":
		return fmt.Sprintf("runbox_%s_windows_%s.zip", v, goarch), "zip", nil
	default:
		return "", "", fmt.Errorf("unsupported Windows architecture %q", goarch)
	}
}

func (a *Adapter) InstallPackage(pkgPath, format, envFile string, stdout io.Writer) error {
	if format != "zip" {
		return fmt.Errorf("unexpected Windows package format %q", format)
	}
	// Stop daemon before replacing runboxd.exe so runboxd.exe is unlocked cleanly.
	if err := a.ServiceControl("stop", envFile, stdout); err != nil {
		return fmt.Errorf("stop daemon before upgrade: %w", err)
	}
	if err := shared.ExtractZipBinariesWindows(pkgPath, a.installDir, map[string]bool{
		"runbox.exe":  true,
		"runboxd.exe": true,
	}); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Installed updated runbox.exe & runboxd.exe into %s\n", a.installDir)
	return nil
}
