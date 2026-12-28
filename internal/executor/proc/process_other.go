//go:build !linux

package proc

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strconv"
)

// UID isolation requires Linux. Other platforms run commands as the current
// user and are meant for development and tests only.
func CanDropPrivileges() bool { return false }

func missingCapabilities() []string { return nil }

func isWindows() bool { return runtime.GOOS == "windows" }

// ReapUID has no meaning without per-identity UIDs.
func ReapUID(int) error { return nil }

func baseEnv(_ string) []string {
	if runtime.GOOS != "windows" {
		return []string{
			"PATH=/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin",
			"LANG=C.UTF-8",
		}
	}
	// cmd.exe needs a handful of Windows variables; everything else in the
	// runner process (including RUNBOX_TOKEN) stays out of the command.
	allowed := []string{"PATH", "SystemRoot", "SystemDrive", "ComSpec", "PATHEXT", "WINDIR", "TEMP", "TMP", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "NUMBER_OF_PROCESSORS", "OS", "PROCESSOR_ARCHITECTURE"}
	env := make([]string, 0, len(allowed))
	// Windows environment names are case insensitive. Normalize the keys so
	// commandEnv can extend PATH even when the shell exports it as Path.
	for _, key := range allowed {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func commandFor(_ int, _ bool, dir, command string, extraEnv []string) *exec.Cmd {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/C", command)
	} else {
		cmd = exec.Command("/bin/sh", "-c", command)
	}
	cmd.Dir = dir
	cmd.Env = commandEnv(dir, extraEnv)
	return cmd
}

func killProcessTree(pid int) error {
	if runtime.GOOS == "windows" {
		if err := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run(); err == nil {
			return nil
		}
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	if err := process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}

func applySharedGID(_ *exec.Cmd, _ uint32) {}
