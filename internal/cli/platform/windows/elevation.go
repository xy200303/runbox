//go:build windows

package windows

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func (a *Adapter) systemInstall() bool {
	return strings.EqualFold(a.installDir, defaultInstallDir())
}

func (a *Adapter) IsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// Per-user and portable executables never request administrator privileges.
func (a *Adapter) NeedsElevation(system bool, writes ...string) bool {
	if !a.systemInstall() || a.IsElevated() {
		return false
	}
	if system {
		return true
	}
	for _, path := range writes {
		if strings.EqualFold(filepath.Clean(path), a.DefaultEnvFile()) || writeDenied(path) {
			return true
		}
	}
	return false
}

// Check replacement and directory creation rights without creating a probe file.
func writeDenied(path string) bool {
	rights := uint32(windows.GENERIC_READ | windows.GENERIC_WRITE | windows.DELETE)
	for {
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return false
		}
		handle, err := windows.CreateFile(name, rights, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
			nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if err == nil {
			windows.CloseHandle(handle)
			if rights == windows.FILE_WRITE_DATA {
				return false
			}
		} else if !os.IsNotExist(err) {
			return os.IsPermission(err)
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false
		}
		// FILE_WRITE_DATA on a directory is FILE_ADD_FILE.
		path, rights = parent, windows.FILE_WRITE_DATA
	}
}

// Keep PowerShell source constant. Windows parses the quoted argument string
// directly, including paths with spaces and PowerShell metacharacters.
const elevateScript = `
$ErrorActionPreference = 'Stop'
try {
    $child = Start-Process -FilePath $env:RUNBOX_UAC_EXE -ArgumentList $env:RUNBOX_UAC_ARGS -Verb RunAs -PassThru -Wait
    exit $child.ExitCode
} catch {
    $cause = $_.Exception
    while ($null -ne $cause) {
        if ($cause -is [ComponentModel.Win32Exception] -and $cause.NativeErrorCode -eq 1223) { exit 1223 }
        $cause = $cause.InnerException
    }
    [Console]::Error.WriteLine($_.Exception.Message)
    exit 1
}
`

func elevationCommand(exe string, args []string) (*exec.Cmd, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	ps := filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.Command(ps, "-NoProfile", "-NonInteractive", "-Command", elevateScript)
	cmd.Dir = filepath.Dir(exe)
	cmd.Env = append(os.Environ(),
		"RUNBOX_UAC_EXE="+exe,
		"RUNBOX_UAC_ARGS="+windows.ComposeCommandLine(append([]string{"--uac-child"}, args...)),
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd, nil
}

const tokenPipeFlag = "--uac-token-pipe="
const tokenPipePrefix = `\\.\pipe\runbox-uac-`
const resultPipeFlag = "--uac-result-pipe="
const resultPipePrefix = `\\.\pipe\runbox-upgrade-result-`

func listenLocalPipe(name string) (net.Listener, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return winio.ListenPipe(name, &winio.PipeConfig{
		SecurityDescriptor: "D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;" + user.User.Sid.String() + ")",
	})
}

// The UAC dialog and the new process command line must not expose a Join or
// Admin token. Use a single local connection, restricted to the caller and
// administrators, only when the command actually carries a token.
func forwardToken(args []string) (net.Listener, error) {
	for i, arg := range args {
		if arg == "--" {
			break
		}
		token, ok := strings.CutPrefix(arg, "--token=")
		if !ok || token == "" {
			continue
		}
		id := rand.Text()
		listener, err := listenLocalPipe(tokenPipePrefix + id)
		if err != nil {
			return nil, err
		}
		args[i] = tokenPipeFlag + id
		go func() {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			_ = json.NewEncoder(conn).Encode(token)
		}()
		return listener, nil
	}
	return nil, nil
}

func (a *Adapter) ElevatedArgs(args []string) ([]string, error) {
	if !a.IsElevated() {
		return nil, errors.New("未获得管理员权限，操作已停止 / Windows administrator privileges were not granted")
	}
	for i, arg := range args {
		if arg == "--" {
			break
		}
		if id, ok := strings.CutPrefix(arg, tokenPipeFlag); ok {
			token, err := receiveToken(id)
			if err != nil {
				return nil, fmt.Errorf("receive token from original terminal: %w", err)
			}
			args[i] = "--token=" + token
		}
	}
	return args, nil
}

func receiveToken(id string) (string, error) {
	if id == "" || strings.ContainsAny(id, "/\\:") {
		return "", errors.New("invalid local pipe name")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := winio.DialPipeContext(ctx, tokenPipePrefix+id)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var token string
	if err := json.NewDecoder(io.LimitReader(conn, 64<<10)).Decode(&token); err != nil {
		return "", err
	}
	if token == "" || strings.ContainsAny(token, "\r\n\x00") {
		return "", errors.New("invalid token")
	}
	return token, nil
}

// RunElevatedChild keeps interactive output in the elevated console. Only
// upgrade errors are sent back, never the wizard's output or token arguments.
func (a *Adapter) RunElevatedChild(args []string, run func([]string) error) error {
	args, err := a.ElevatedArgs(args)
	if err != nil {
		return err
	}
	return runWithUpgradeReport(args, run)
}

func runWithUpgradeReport(args []string, run func([]string) error) error {
	if len(args) == 0 || !strings.HasPrefix(args[0], resultPipeFlag) {
		return run(args)
	}
	id := strings.TrimPrefix(args[0], resultPipeFlag)
	if id == "" || strings.ContainsAny(id, "/\\:") || len(args) < 2 || args[1] != "upgrade" {
		return errors.New("invalid upgrade result pipe")
	}
	err := run(args[1:])
	if err == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, dialErr := winio.DialPipeContext(ctx, resultPipePrefix+id)
	if dialErr == nil {
		defer conn.Close()
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		// An unavailable parent must not replace the original error.
		_ = json.NewEncoder(conn).Encode(upgradeDiagnostic(err))
	}
	return err
}

var diagnosticURL = regexp.MustCompile(`(?i)https?://\S+`)

func upgradeDiagnostic(err error) string {
	message := err.Error()
	var request *url.Error
	if errors.As(err, &request) {
		// Redirect targets may carry signatures. Retain the underlying cause only.
		if request.Timeout() {
			return "upgrade HTTP request timed out"
		}
		message = "upgrade HTTP request failed: " + request.Err.Error()
	}
	return diagnosticURL.ReplaceAllString(message, "[URL]")
}

// The elevated process has a separate console, so CombinedOutput only
// captures errors raised by PowerShell itself. Open the listener before UAC.
func withUpgradeReport(args []string, launch func([]string) error) error {
	if len(args) == 0 || args[0] != "upgrade" {
		return launch(args)
	}
	id := rand.Text()
	listener, err := listenLocalPipe(resultPipePrefix + id)
	if err != nil {
		return fmt.Errorf("create upgrade result pipe: %w", err)
	}
	result := make(chan string, 1)
	go func() {
		defer close(result)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		var message string
		if json.NewDecoder(io.LimitReader(conn, 8192)).Decode(&message) == nil {
			message = strings.Map(func(r rune) rune {
				if unicode.IsControl(r) {
					return ' '
				}
				return r
			}, message)
			result <- strings.Join(strings.Fields(message), " ")
		}
	}()
	err = launch(append([]string{resultPipeFlag + id}, args...))
	listener.Close()
	if err != nil && !errors.Is(err, context.Canceled) {
		if message := <-result; message != "" {
			return fmt.Errorf("%s: %w", message, err)
		}
	}
	return err
}

func (a *Adapter) RunElevated(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	pipe, err := forwardToken(args)
	if err != nil {
		return err
	}
	if pipe != nil {
		defer pipe.Close()
	}
	return withUpgradeReport(args, func(child []string) error {
		cmd, err := elevationCommand(exe, child)
		if err != nil {
			return err
		}
		return waitForElevation(cmd)
	})
}

func waitForElevation(cmd *exec.Cmd) error {
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == int(windows.ERROR_CANCELLED) {
		return context.Canceled
	}
	if err != nil {
		if message := strings.TrimSpace(string(output)); message != "" {
			return fmt.Errorf("%s: %w", message, err)
		}
		return err
	}
	return nil
}
