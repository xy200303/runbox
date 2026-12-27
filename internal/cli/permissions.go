package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/xy200303/runbox/internal/cli/platform"
)

// Implemented only by the Windows adapter. Decide after parsing the real flags
// and before any interactive input, downloads, configuration or service changes.
type elevationPlatform interface {
	NeedsElevation(system bool, writes ...string) bool
	RunElevated(args []string) error
}

func parseManagedFlags(fs *flag.FlagSet, args []string, stdout io.Writer) (bool, error) {
	if err := parseInterspersed(fs, args); err != nil {
		return false, err
	}
	return authorizeCommand(platform.Current(), fs, stdout)
}

func authorizeCommand(plat platform.Adapter, fs *flag.FlagSet, stdout io.Writer) (bool, error) {
	manager, ok := plat.(elevationPlatform)
	if !ok {
		return false, nil
	}
	enabled := func(key string) bool {
		f := fs.Lookup(key)
		return f != nil && f.Value.String() == "true"
	}
	var system bool
	var paths []string
	switch fs.Name() {
	case "start", "stop", "restart", "upgrade":
		system = true
	case "setup", "mode":
		system = !enabled("no-restart")
	case "mode server", "join", "cluster init":
		system = enabled("restart")
	case "pull":
		if !enabled("save") {
			return false, nil
		}
	case "mirror":
		if !enabled("env-only") {
			paths = append(paths, "daemon-json")
		}
	case "schedule":
		// Scheduling persists the local setting even when using the Admin API.
	case "logs":
		file, err := os.Open(plat.DefaultLogFile())
		if err == nil {
			file.Close()
		}
		if !os.IsPermission(err) {
			return false, nil
		}
		system = true
	default:
		return false, nil
	}

	paths = append(paths, "env-file")
	resolved := make(map[string]string, len(paths))
	var writes []string
	for _, key := range paths {
		path, err := filepath.Abs(fs.Lookup(key).Value.String())
		if err != nil {
			return false, fmt.Errorf("resolve --%s: %w", key, err)
		}
		resolved[key] = path
		writes = append(writes, path)
	}
	if !manager.NeedsElevation(system, writes...) {
		if protector, ok := plat.(interface{ ProtectConfig(string) error }); ok && fs.Name() != "logs" && fs.Name() != "stop" {
			if err := protector.ProtectConfig(resolved["env-file"]); err != nil {
				return false, fmt.Errorf("protect %s: %w", resolved["env-file"], err)
			}
		}
		return false, nil
	}
	// Rebuild only successfully parsed flags. Pin paths before the new process
	// switches working directory, including the original user's Docker config.
	for key, value := range resolved {
		if err := fs.Set(key, value); err != nil {
			return false, err
		}
	}
	if fs.Name() == "schedule" && fs.Lookup("token").Value.String() == "" && os.Getenv("RUNBOX_TOKEN") != "" {
		if err := fs.Set("token", os.Getenv("RUNBOX_TOKEN")); err != nil {
			return false, err
		}
	}
	child := strings.Fields(fs.Name())
	fs.Visit(func(f *flag.Flag) {
		child = append(child, "--"+f.Name+"="+f.Value.String())
	})
	if fs.NArg() > 0 {
		child = append(child, "--")
		child = append(child, fs.Args()...)
	}
	fmt.Fprintf(stdout, "runbox %s · 正在请求 Windows 管理员授权 / Requesting Windows administrator approval…\n", fs.Name())
	if err := manager.RunElevated(child); err != nil {
		if errors.Is(err, context.Canceled) {
			return true, errors.New("已取消 Windows 管理员授权，未执行操作 / Windows administrator approval was canceled")
		}
		return true, fmt.Errorf("runbox %s failed in the administrator window: %w", fs.Name(), err)
	}
	fmt.Fprintf(stdout, "runbox %s · 操作已完成 / Operation completed.\n", fs.Name())
	return true, nil
}
