package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/cli/platform"
	"github.com/xy200303/runbox/internal/shared/docker"
)

var defaultChinaDockerDaemonMirrors = []string{
	"https://docker.1ms.run",
	"https://docker.xuanyuan.me",
	"https://docker.m.daocloud.io",
}

func parseMirrorList(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if strings.EqualFold(trimmed, "none") || strings.EqualFold(trimmed, "off") || strings.EqualFold(trimmed, "false") {
		return []string{}
	}
	var out []string
	for _, part := range strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t'
	}) {
		m := strings.Trim(strings.TrimSpace(part), "/")
		m = strings.TrimPrefix(strings.TrimPrefix(m, "https://"), "http://")
		m = strings.Trim(m, "/")
		if m != "" && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

func effectivePullMirrors(rawEnv string, enableFallback bool) []string {
	if strings.EqualFold(strings.TrimSpace(rawEnv), "none") || strings.EqualFold(strings.TrimSpace(rawEnv), "off") {
		if !enableFallback {
			return nil
		}
	}
	configured := parseMirrorList(rawEnv)
	if len(configured) > 0 {
		return configured
	}
	return slices.Clone(docker.DefaultChinaRegistryMirrors)
}

// mergeDockerDaemonMirrors non-destructively merges registry-mirrors into
// daemon.json while preserving existing keys (such as runtimes.runsc).
func mergeDockerDaemonMirrors(daemonJSONPath string, mirrors []string) (bool, error) {
	doc := map[string]any{}
	if raw, err := os.ReadFile(daemonJSONPath); err == nil {
		if len(strings.TrimSpace(string(raw))) > 0 {
			if err := json.Unmarshal(raw, &doc); err != nil {
				return false, fmt.Errorf("parse %s: %w", daemonJSONPath, err)
			}
		}
	} else if !os.IsNotExist(err) {
		return false, err
	}

	var current []string
	if existing, ok := doc["registry-mirrors"]; ok && existing != nil {
		arr, ok := existing.([]any)
		if !ok {
			return false, fmt.Errorf("%s: registry-mirrors is not a JSON array", daemonJSONPath)
		}
		for _, item := range arr {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				current = append(current, strings.TrimRight(strings.TrimSpace(s), "/"))
			}
		}
	}

	changed := false
	for _, m := range mirrors {
		norm := strings.TrimRight(strings.TrimSpace(m), "/")
		if norm == "" {
			continue
		}
		if !strings.HasPrefix(norm, "http://") && !strings.HasPrefix(norm, "https://") {
			norm = "https://" + norm
		}
		if !slices.Contains(current, norm) {
			current = append(current, norm)
			changed = true
		}
	}
	if !changed {
		return false, nil
	}

	doc["registry-mirrors"] = current
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return false, err
	}
	encoded = append(encoded, '\n')

	if err := os.MkdirAll(filepath.Dir(daemonJSONPath), 0755); err != nil {
		return false, err
	}
	tmp := daemonJSONPath + ".runbox.tmp"
	if err := os.WriteFile(tmp, encoded, 0644); err != nil {
		return false, err
	}
	return true, os.Rename(tmp, daemonJSONPath)
}

func isTerminalWriter(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

// pullImageInteractive invokes the host's own Docker service first (automatically
// utilizing any registry-mirrors already configured in Docker), renders a smooth
// Charm gradient progress bar, and falls back to mirror prefixes only if stalled/failed.
func pullImageInteractive(ctx context.Context, dkr *docker.DockerClient, image string, mirrors []string, stdout io.Writer) (string, error) {
	forceTTY := os.Getenv("RUNBOX_INSTALL_TTY") != ""
	onProg, finish := newStyledPullProgressPrinter(stdout, forceTTY)
	used, err := dkr.PullImageWithOptions(ctx, image, docker.PullOptions{
		Mirrors:      mirrors,
		StallTimeout: 35 * time.Second,
		OnProgress:   onProg,
	})
	finish()
	return used, err
}

func inspectSystemDockerMirrors(dockerEndpoint string) []string {
	dkr := docker.NewDockerClient(dockerEndpoint)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	info, err := dkr.InspectDaemon(ctx)
	if err != nil {
		return nil
	}
	return info.RegistryMirrors
}

func cmdMirror(args []string, stdout io.Writer) error {
	plat := platform.Current()
	fs := flag.NewFlagSet("mirror", flag.ContinueOnError)
	daemonJSON := fs.String("daemon-json", plat.DefaultDockerDaemonJSON(), "path to Docker daemon.json")
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	mirrorsFlag := fs.String("mirrors", strings.Join(defaultChinaDockerDaemonMirrors, ","), "comma-separated Docker Hub registry mirrors")
	reloadDocker := fs.Bool("reload", false, "reload or restart Docker Engine after updating daemon.json")
	envOnly := fs.Bool("env-only", false, "only write RUNBOX_IMAGE_MIRRORS to runboxd.env without editing daemon.json")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}

	hosts := parseMirrorList(*mirrorsFlag)
	if len(hosts) == 0 {
		hosts = slices.Clone(docker.DefaultChinaRegistryMirrors)
	}
	var httpsURLs []string
	for _, h := range hosts {
		httpsURLs = append(httpsURLs, "https://"+h)
	}

	if !*envOnly {
		changed, err := mergeDockerDaemonMirrors(*daemonJSON, httpsURLs)
		if err != nil {
			return err
		}
		if changed {
			fmt.Fprintf(stdout, "Updated %s with registry-mirrors: %s\n", *daemonJSON, strings.Join(httpsURLs, ", "))
			if *reloadDocker {
				plat.ReloadDocker(stdout)
			}
		} else {
			fmt.Fprintf(stdout, "Docker registry-mirrors already present in %s\n", *daemonJSON)
		}
	}

	if err := updateEnvFile(*envFile, map[string]string{
		"RUNBOX_IMAGE_MIRRORS": strings.Join(hosts, ","),
	}); err != nil {
		return fmt.Errorf("update %s: %w", *envFile, err)
	}
	fmt.Fprintf(stdout, "Configured RUNBOX_IMAGE_MIRRORS=%s in %s\n", strings.Join(hosts, ","), *envFile)
	return nil
}
