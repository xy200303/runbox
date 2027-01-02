package docker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// DefaultChinaRegistryMirrors lists public Docker Hub pull-through mirrors used
// only as fallback sources if the host Docker daemon's own pull fails or stalls.
var DefaultChinaRegistryMirrors = []string{
	"docker.1ms.run",
	"docker.1panel.live",
	"hub.rat.dev",
}

// PullProgress reports live layer download state from Docker's /images/create stream.
type PullProgress struct {
	Source      string
	LayerID     string
	Status      string
	Downloaded  int64
	Total       int64
	DoneLayers  int
	TotalLayers int
}

// PullEvent mirrors a single raw JSON status line from Docker Engine's
// /images/create stream, including Docker's pre-formatted per-layer bar.
type PullEvent struct {
	Source   string
	ID       string
	Status   string
	Progress string
}

// PullOptions configures fallback mirrors, stall detection and progress callbacks.
// Note: the official image name is ALWAYS tried first via the host Docker service
// so any registry-mirrors already configured in Docker are used natively.
type PullOptions struct {
	Mirrors      []string
	StallTimeout time.Duration
	OnProgress   func(PullProgress)
	OnEvent      func(PullEvent)
}

// RollingFallbackImage returns the matching rolling tag (e.g. xy200303/runbox:latest)
// for a pinned official version tag, or "" if none applies.
func RollingFallbackImage(image string) string {
	return rollingFallbackImage(image)
}

func (d *DockerClient) ImageExists(ctx context.Context, image string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	escaped := url.PathEscape(image)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.baseURL+"/images/"+escaped+"/json", nil)
	if err != nil {
		return false, err
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("inspect image returned HTTP %d", resp.StatusCode)
	}
	return true, nil
}

// RewriteMirrorImage rewrites a Docker Hub image reference (such as
// xy200303/runbox:v0.6.0) onto a pull-through mirror host. It returns "" if
// image already targets a non-Docker-Hub private registry.
func RewriteMirrorImage(image, mirrorHost string) string {
	img := strings.TrimSpace(image)
	host := strings.Trim(strings.TrimSpace(mirrorHost), "/")
	host = strings.TrimPrefix(strings.TrimPrefix(host, "https://"), "http://")
	host = strings.Trim(host, "/")
	if img == "" || host == "" {
		return ""
	}
	first, rest, hasSlash := strings.Cut(img, "/")
	if !hasSlash {
		return host + "/library/" + img
	}
	if strings.ContainsAny(first, ".:") || first == "localhost" {
		switch first {
		case "docker.io", "index.docker.io", "registry-1.docker.io":
			if !strings.Contains(rest, "/") {
				return host + "/library/" + rest
			}
			return host + "/" + rest
		default:
			return ""
		}
	}
	return host + "/" + img
}

func splitRepoTag(image string) (repo, tag string) {
	lastSlash := strings.LastIndex(image, "/")
	lastColon := strings.LastIndex(image, ":")
	if lastColon > lastSlash {
		return image[:lastColon], image[lastColon+1:]
	}
	return image, "latest"
}

func rollingFallbackImage(image string) string {
	repo, tag := splitRepoTag(strings.TrimSpace(image))
	if repo != "xy200303/runbox" || !strings.HasPrefix(tag, "v") {
		return ""
	}
	switch {
	case strings.HasSuffix(tag, "-minimal"):
		return repo + ":latest-minimal"
	case strings.HasSuffix(tag, "-toolbox"):
		return repo + ":latest-toolbox"
	default:
		return repo + ":latest"
	}
}

// TagImage tags sourceImage as targetImage inside the local Docker Engine.
func (d *DockerClient) TagImage(ctx context.Context, sourceImage, targetImage string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	repo, tag := splitRepoTag(targetImage)
	q := url.Values{"repo": {repo}, "tag": {tag}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.baseURL+"/images/"+url.PathEscape(sourceImage)+"/tag?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("docker tag %s -> %s failed (HTTP %d): %s", sourceImage, targetImage, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

// UntagImage removes an auxiliary mirror tag without force-deleting shared layers.
func (d *DockerClient) UntagImage(ctx context.Context, image string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, d.baseURL+"/images/"+url.PathEscape(image), nil)
	if err != nil {
		return err
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// PullImage streams /images/create until Docker finishes downloading layers.
func (d *DockerClient) PullImage(ctx context.Context, image string) error {
	_, err := d.PullImageWithOptions(ctx, image, PullOptions{})
	return err
}

// PullImageWithOptions pulls image via the system Docker daemon FIRST (reusing
// any registry-mirrors already configured in Docker), and falls back to
// pull-through mirror prefixes + re-tagging only if the primary pull fails or stalls.
func (d *DockerClient) PullImageWithOptions(ctx context.Context, image string, opts PullOptions) (string, error) {
	var candidates []string
	seen := map[string]bool{}
	add := func(ref string) {
		if ref != "" && !seen[ref] {
			seen[ref] = true
			candidates = append(candidates, ref)
		}
	}
	add(image)
	for _, m := range opts.Mirrors {
		add(RewriteMirrorImage(image, m))
	}

	var errs []string
	for _, cand := range candidates {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		err := d.pullSingleImage(ctx, cand, opts.StallTimeout, opts.OnProgress, opts.OnEvent)
		if err == nil {
			if cand != image {
				if tagErr := d.TagImage(ctx, cand, image); tagErr != nil {
					errs = append(errs, tagErr.Error())
					continue
				}
				_ = d.UntagImage(ctx, cand)
			}
			return cand, nil
		}
		errs = append(errs, err.Error())
	}
	joinedErr := strings.Join(errs, "; ")
	if fallback := rollingFallbackImage(image); fallback != "" &&
		(strings.Contains(strings.ToLower(joinedErr), "not found") || strings.Contains(strings.ToLower(joinedErr), "manifest unknown")) {
		used, fbErr := d.PullImageWithOptions(ctx, fallback, opts)
		if fbErr == nil {
			if tagErr := d.TagImage(ctx, fallback, image); tagErr == nil {
				return used, nil
			}
		}
	}
	return "", errors.New(joinedErr)
}

func (d *DockerClient) pullSingleImage(ctx context.Context, source string, stallTimeout time.Duration, onProgress func(PullProgress), onEvent func(PullEvent)) error {
	attemptCtx, cancelAttempt := context.WithCancel(ctx)
	defer cancelAttempt()

	var lastActivityNano atomic.Int64
	lastActivityNano.Store(time.Now().UnixNano())
	var stalled atomic.Bool

	if stallTimeout > 0 {
		done := make(chan struct{})
		defer close(done)
		go func() {
			ticker := time.NewTicker(min(2*time.Second, max(20*time.Millisecond, stallTimeout/3)))
			defer ticker.Stop()
			for {
				select {
				case <-done:
					return
				case <-attemptCtx.Done():
					return
				case <-ticker.C:
					elapsed := time.Duration(time.Now().UnixNano() - lastActivityNano.Load())
					if elapsed > stallTimeout {
						stalled.Store(true)
						cancelAttempt()
						return
					}
				}
			}
		}()
	}

	q := url.Values{"fromImage": {source}}
	req, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, d.baseURL+"/images/create?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := d.http.Do(req)
	if err != nil {
		if stalled.Load() {
			return fmt.Errorf("docker pull %s stalled for %s", source, stallTimeout)
		}
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("docker pull %s failed (HTTP %d): %s", source, resp.StatusCode, strings.TrimSpace(string(msg)))
	}

	layerCur := map[string]int64{}
	layerTot := map[string]int64{}
	layerDone := map[string]bool{}
	layersSeen := map[string]bool{}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64<<10), 2<<20)
	for scanner.Scan() {
		lastActivityNano.Store(time.Now().UnixNano())
		var evt struct {
			ID             string `json:"id"`
			Status         string `json:"status"`
			Progress       string `json:"progress"`
			Error          string `json:"error"`
			ProgressDetail struct {
				Current int64 `json:"current"`
				Total   int64 `json:"total"`
			} `json:"progressDetail"`
		}
		if json.Unmarshal(scanner.Bytes(), &evt) != nil {
			continue
		}
		if evt.Error != "" {
			return fmt.Errorf("docker pull %s: %s", source, evt.Error)
		}
		if onEvent != nil && (evt.Status != "" || evt.ID != "") {
			onEvent(PullEvent{
				Source:   source,
				ID:       evt.ID,
				Status:   evt.Status,
				Progress: evt.Progress,
			})
		}
		if evt.ID != "" && !strings.Contains(evt.Status, "Pulling from ") {
			layersSeen[evt.ID] = true
			if evt.ProgressDetail.Total > layerTot[evt.ID] {
				layerTot[evt.ID] = evt.ProgressDetail.Total
			}
			if evt.ProgressDetail.Current > layerCur[evt.ID] {
				layerCur[evt.ID] = evt.ProgressDetail.Current
			}
			switch evt.Status {
			case "Pull complete", "Already exists":
				layerDone[evt.ID] = true
				if layerTot[evt.ID] > 0 {
					layerCur[evt.ID] = layerTot[evt.ID]
				}
			case "Download complete":
				if layerTot[evt.ID] > 0 {
					layerCur[evt.ID] = layerTot[evt.ID]
				}
			}
		}
		if onProgress != nil {
			var sumCur, sumTot int64
			for id := range layersSeen {
				sumCur += layerCur[id]
				sumTot += layerTot[id]
			}
			onProgress(PullProgress{
				Source:      source,
				LayerID:     evt.ID,
				Status:      evt.Status,
				Downloaded:  sumCur,
				Total:       sumTot,
				DoneLayers:  len(layerDone),
				TotalLayers: len(layersSeen),
			})
		}
	}
	if err := scanner.Err(); err != nil {
		if stalled.Load() {
			return fmt.Errorf("docker pull %s stalled for %s", source, stallTimeout)
		}
		return err
	}
	return nil
}
