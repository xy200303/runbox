package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/xy200303/runbox/internal/pool"
)

const defaultDockerDaemonJSON = "/etc/docker/daemon.json"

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

func effectivePullMirrors(rawEnv string, chinaMirror bool) []string {
	if strings.EqualFold(strings.TrimSpace(rawEnv), "none") || strings.EqualFold(strings.TrimSpace(rawEnv), "off") {
		if !chinaMirror {
			return nil
		}
	}
	configured := parseMirrorList(rawEnv)
	if len(configured) > 0 {
		return configured
	}
	// Always provide domestic mirrors as a zero-impact fallback chain after Docker Hub
	// (or as primary when --china-mirror is set).
	return slices.Clone(pool.DefaultChinaRegistryMirrors)
}

// mergeDockerDaemonMirrors non-destructively merges registry-mirrors into
// /etc/docker/daemon.json while preserving existing keys (such as runtimes.runsc).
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

func newPullProgressPrinter(w io.Writer, forceTTY bool) (func(pool.PullProgress), func()) {
	tty := forceTTY || isTerminalWriter(w)
	var mu sync.Mutex
	var lastRender time.Time
	lastBucket := -1
	lastSource := ""
	renderedLine := false

	onProgress := func(p pool.PullProgress) {
		mu.Lock()
		defer mu.Unlock()

		if p.Source != "" && p.Source != lastSource {
			if tty && renderedLine {
				fmt.Fprintln(w)
				renderedLine = false
			}
			if lastSource != "" {
				fmt.Fprintf(w, "  Switching to mirror source: %s\n", p.Source)
			}
			lastSource = p.Source
			lastBucket = -1
		}

		pct := 0
		if p.Total > 0 {
			pct = int((p.Downloaded * 100) / p.Total)
			if pct > 100 {
				pct = 100
			}
		} else if p.TotalLayers > 0 {
			pct = (p.DoneLayers * 100) / p.TotalLayers
		}

		now := time.Now()
		if tty {
			if now.Sub(lastRender) < 90*time.Millisecond && pct < 100 && p.DoneLayers < p.TotalLayers {
				return
			}
			lastRender = now
			const barWidth = 24
			filled := (pct * barWidth) / 100
			if filled > barWidth {
				filled = barWidth
			}
			bar := strings.Repeat("#", filled) + strings.Repeat("-", barWidth-filled)
			if p.Total > 0 {
				fmt.Fprintf(w, "\r  [%s] %3d%%  %6.1f / %6.1f MB  (layers %d/%d)   ",
					bar, pct, float64(p.Downloaded)/(1024*1024), float64(p.Total)/(1024*1024), p.DoneLayers, p.TotalLayers)
			} else if p.TotalLayers > 0 {
				fmt.Fprintf(w, "\r  [%s] %3d%%  layers %d/%d (%s)   ",
					bar, pct, p.DoneLayers, p.TotalLayers, p.Status)
			} else if p.Status != "" {
				fmt.Fprintf(w, "\r  %s...   ", p.Status)
			}
			renderedLine = true
			return
		}

		bucket := pct / 20
		if bucket != lastBucket && (p.Total > 0 || p.TotalLayers > 0) {
			lastBucket = bucket
			if p.Total > 0 {
				fmt.Fprintf(w, "  Progress: %d%% (%.1f / %.1f MB, layers %d/%d)\n",
					pct, float64(p.Downloaded)/(1024*1024), float64(p.Total)/(1024*1024), p.DoneLayers, p.TotalLayers)
			} else {
				fmt.Fprintf(w, "  Progress: layers %d/%d\n", p.DoneLayers, p.TotalLayers)
			}
		}
	}

	finish := func() {
		mu.Lock()
		defer mu.Unlock()
		if tty && renderedLine {
			fmt.Fprintln(w)
			renderedLine = false
		}
	}
	return onProgress, finish
}

func pullImageInteractive(ctx context.Context, dkr *pool.DockerClient, image string, mirrors []string, preferMirror bool, stdout io.Writer) (string, error) {
	forceTTY := os.Getenv("RUNBOX_INSTALL_TTY") != ""
	onProg, finish := newPullProgressPrinter(stdout, forceTTY)
	used, err := dkr.PullImageWithOptions(ctx, image, pool.PullOptions{
		Mirrors:      mirrors,
		PreferMirror: preferMirror,
		StallTimeout: 35 * time.Second,
		OnProgress:   onProg,
	})
	finish()
	return used, err
}

func cmdMirror(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("mirror", flag.ContinueOnError)
	daemonJSON := fs.String("daemon-json", defaultDockerDaemonJSON, "path to Docker daemon.json")
	envFile := fs.String("env-file", defaultEnvFile, "path to runboxd.env")
	mirrorsFlag := fs.String("mirrors", strings.Join(defaultChinaDockerDaemonMirrors, ","), "comma-separated Docker Hub registry mirrors")
	reloadDocker := fs.Bool("reload", false, "reload or restart Docker Engine after updating daemon.json")
	envOnly := fs.Bool("env-only", false, "only write RUNBOX_IMAGE_MIRRORS to runboxd.env without editing daemon.json")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}

	hosts := parseMirrorList(*mirrorsFlag)
	if len(hosts) == 0 {
		hosts = slices.Clone(pool.DefaultChinaRegistryMirrors)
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
				reloadDockerDaemon(stdout)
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

func reloadDockerDaemon(stdout io.Writer) {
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
