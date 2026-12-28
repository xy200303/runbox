//go:build windows

package windows

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestInstallScope(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ProgramFiles", filepath.Join(root, "Program Files"))
	t.Setenv("ProgramData", filepath.Join(root, "ProgramData"))
	t.Setenv("LOCALAPPDATA", filepath.Join(root, "AppData", "Local"))
	machine := &Adapter{installDir: strings.ToUpper(defaultInstallDir())}
	if machine.userInstall() || machine.NeedsElevation(true) == windows.GetCurrentProcessToken().IsElevated() {
		t.Fatal("system install must request consent only from a non-elevated process")
	}
	user := &Adapter{installDir: filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "runbox")}
	wantRoot := filepath.Join(os.Getenv("LOCALAPPDATA"), "Runbox")
	if !user.userInstall() || user.NeedsElevation(true) || user.DefaultRootDir() != wantRoot ||
		user.DefaultEnvFile() != filepath.Join(wantRoot, "runboxd.env") ||
		user.DefaultLogFile() != filepath.Join(wantRoot, "logs", "runboxd.log") {
		t.Fatal("per-user install must keep its own daemon, config and logs")
	}
	if (&Adapter{installDir: root}).NeedsElevation(true) {
		t.Fatal("portable executable requested elevation")
	}
	if machine.NeedsElevation(false, filepath.Join(root, "writable.env")) {
		t.Fatal("a writable custom file should not trigger a prompt")
	}
	if machine.NeedsElevation(false, machine.DefaultEnvFile()) == machine.IsElevated() {
		t.Fatal("system configuration requires an elevated token")
	}
	if !machine.IsElevated() {
		if _, err := machine.ElevatedArgs([]string{"restart"}); err == nil {
			t.Fatal("unelevated child could repeat the request")
		}
	}
}

func TestUACTokenForwarding(t *testing.T) {
	args := []string{"join", "--token=example-sensitive-value", "--", "https://node.test"}
	listener, err := forwardToken(args)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	id, ok := strings.CutPrefix(args[1], tokenPipeFlag)
	if !ok || strings.Contains(strings.Join(args, " "), "example-sensitive-value") {
		t.Fatal("token in child command line")
	}
	token, err := receiveToken(id)
	if err != nil || token != "example-sensitive-value" {
		t.Fatalf("local token transfer failed: %v", err)
	}
}

func TestElevationPowerShell(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "Runbox 测试 & tools.exe")
	args := []string{"upgrade", "--env-file", `C:\my dir\配置 & $x's.env`, "--version", "v1.2.3"}
	for _, tc := range []struct{ name, result, wantErr string }{
		{"success", "return [pscustomobject]@{ExitCode = 0}", ""},
		{"failure", "return [pscustomobject]@{ExitCode = 7}", "exit status 7"},
		{"canceled", "throw [ComponentModel.Win32Exception]::new(1223)", "canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd, err := elevationCommand(exe, args)
			if err != nil {
				t.Fatal(err)
			}
			// Substitute only the prompt. No executable is launched with RunAs.
			last := len(cmd.Args) - 1
			script := strings.ReplaceAll(cmd.Args[last], "Start-Process", "Test-UpgradePrompt")
			cmd.Args[last] = `
function Test-UpgradePrompt {
    param($FilePath, $ArgumentList, $Verb, [switch]$PassThru, [switch]$Wait)
    if ($FilePath -ne $env:RUNBOX_UAC_EXE -or $ArgumentList -ne $env:RUNBOX_UAC_ARGS -or
        $Verb -ne 'RunAs' -or !$PassThru -or !$Wait) { throw 'unexpected elevation options' }
    ` + tc.result + "\n}\n" + script
			line := strings.TrimPrefix(cmd.Env[len(cmd.Env)-1], "RUNBOX_UAC_ARGS=")
			got, err := windows.DecomposeCommandLine(line)
			if err != nil || !slices.Equal(got, append([]string{"--uac-child"}, args...)) {
				t.Fatalf("argument round trip = %q, %v", got, err)
			}
			err = waitForElevation(cmd)
			if tc.name == "canceled" && !errors.Is(err, context.Canceled) {
				t.Fatalf("expected cancellation, got %v", err)
			}
			if (err == nil) != (tc.wantErr == "") || (err != nil && !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("got %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestUpgradeReport(t *testing.T) {
	exit := errors.New("exit status 1")
	for _, tc := range []struct {
		name  string
		cause error
		want  string
	}{
		{"success", nil, ""},
		{"timeout", errors.New("stop daemon before upgrade: timed out waiting for RunboxDaemon"), "timed out waiting for RunboxDaemon"},
		{"unicode", errors.New("安装失败：拒绝访问"), "拒绝访问"},
		{"plain URL", errors.New("failed to fetch https://example.com/?signature=secret\n\x1b[2J"), "failed to fetch [URL]"},
		{"signed redirect", fmt.Errorf("download: %w", &url.Error{Op: "Get", URL: "https://example.com/file?signature=secret", Err: errors.New("connection refused")}), "connection refused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"upgrade", "--version=v0.6.9", "--env-file=C:\\my dir\\配置.env"}
			err := withUpgradeReport(args, func(child []string) error {
				got := runWithUpgradeReport(child, func(actual []string) error {
					if !slices.Equal(actual, args) {
						t.Fatal("child arguments changed")
					}
					return tc.cause
				})
				if got != tc.cause {
					t.Fatal("original elevated error lost")
				}
				if got != nil {
					return exit
				}
				return nil
			})
			if tc.cause == nil {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if !errors.Is(err, exit) || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "secret") || strings.ContainsAny(err.Error(), "\x1b\r\n") {
				t.Fatalf("invalid parent diagnostic: %v", err)
			}
		})
	}
	for _, failure := range []error{context.Canceled, exit} {
		if err := withUpgradeReport([]string{"upgrade"}, func([]string) error { return failure }); err != failure {
			t.Fatalf("launch failure lost: %v", err)
		}
	}
}

func TestUpgradeReportRejectsInvalidPipe(t *testing.T) {
	for _, args := range [][]string{{resultPipeFlag, "upgrade"}, {resultPipeFlag + "x/y", "upgrade"}, {resultPipeFlag + "id", "token"}} {
		if err := runWithUpgradeReport(args, func([]string) error { t.Fatal("unexpected execution"); return nil }); err == nil {
			t.Fatal("invalid pipe accepted")
		}
	}
}
