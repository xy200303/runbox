// Package pool orchestrates shared, dedicated and ephemeral sandbox containers
// via the local Docker Engine API and forwards execution streams over UDS.
package pool

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// DefaultChinaRegistryMirrors lists public Docker Hub pull-through mirrors used
// as fallback sources when mainland China hosts cannot reach registry-1.docker.io.
var DefaultChinaRegistryMirrors = []string{
	"docker.1ms.run",
	"docker.xuanyuan.me",
	"docker.m.daocloud.io",
}

// DockerClient talks directly to the Docker Engine REST API over Unix socket or HTTP.
type DockerClient struct {
	baseURL string
	http    *http.Client
}

// NewDockerClient connects to a Unix socket path (e.g. /var/run/docker.sock) or
// an http(s):// endpoint (used in tests or TCP daemon setups).
func NewDockerClient(endpoint string) *DockerClient {
	trimmed := strings.TrimSpace(endpoint)
	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		return &DockerClient{
			baseURL: strings.TrimRight(trimmed, "/"),
			http:    &http.Client{Timeout: 25 * time.Minute},
		}
	}
	sock := strings.TrimPrefix(trimmed, "unix://")
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		},
	}
	return &DockerClient{
		baseURL: "http://docker",
		http:    &http.Client{Transport: transport, Timeout: 25 * time.Minute},
	}
}

// ContainerSpec describes one hardened runbox-exec container to launch.
type ContainerSpec struct {
	Name          string
	ContainerID   string
	Scope         string
	Image         string
	Tier          string
	TenantMode    string
	Subject       string
	OneShot       bool
	PublicKeyHex  string
	WorkspaceBind string
	SocketDirBind string
	Runtime       string
	NetworkNone   bool
	CPUs          float64
	MemoryMB      int64
	PIDs          int64
}

// ManagedContainer summarizes a container carrying runbox.managed=true.
type ManagedContainer struct {
	DockerID    string
	ContainerID string
	Tier        string
	Scope       string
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

// PullOptions configures mirror fallbacks, stall detection and progress callbacks.
type PullOptions struct {
	Mirrors      []string
	PreferMirror bool
	StallTimeout time.Duration
	OnProgress   func(PullProgress)
}

func (d *DockerClient) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.baseURL+"/_ping", nil)
	if err != nil {
		return err
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("docker ping returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// DetectRuntimes inspects Docker /info and returns registered OCI runtime names.
func (d *DockerClient) DetectRuntimes(ctx context.Context) (map[string]bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.baseURL+"/info", nil)
	if err != nil {
		return nil, err
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("docker info returned HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Runtimes map[string]any `json:"Runtimes"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&payload); err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(payload.Runtimes))
	for k := range payload.Runtimes {
		out[k] = true
	}
	return out, nil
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
// xy200303/runbox:v0.5.1) onto a pull-through mirror host. It returns "" if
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

// PullImageWithOptions pulls image with real-time progress reporting, stall
// timeout detection, and automatic pull-through mirror fallback + re-tagging.
func (d *DockerClient) PullImageWithOptions(ctx context.Context, image string, opts PullOptions) (string, error) {
	var candidates []string
	seen := map[string]bool{}
	add := func(ref string) {
		if ref != "" && !seen[ref] {
			seen[ref] = true
			candidates = append(candidates, ref)
		}
	}
	if !opts.PreferMirror {
		add(image)
	}
	for _, m := range opts.Mirrors {
		add(RewriteMirrorImage(image, m))
	}
	if opts.PreferMirror {
		add(image)
	}

	var errs []string
	for _, cand := range candidates {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		err := d.pullSingleImage(ctx, cand, opts.StallTimeout, opts.OnProgress)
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

func (d *DockerClient) pullSingleImage(ctx context.Context, source string, stallTimeout time.Duration, onProgress func(PullProgress)) error {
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

// CreateAndStart launches a hardened runbox-exec container without host port bindings.
func (d *DockerClient) CreateAndStart(ctx context.Context, spec ContainerSpec) (string, error) {
	env := []string{
		"RUNBOX_EXEC_SOCKET=/run/runbox-sock/exec.sock",
		"RUNBOX_ROOT=/workspace",
		"RUNBOX_TENANT_MODE=" + spec.TenantMode,
		"RUNBOX_CONTAINER_ID=" + spec.ContainerID,
		"RUNBOX_EXEC_PUBLIC_KEY=" + spec.PublicKeyHex,
	}
	if spec.Subject != "" {
		env = append(env, "RUNBOX_EXEC_SUBJECT="+spec.Subject)
	}
	if spec.OneShot {
		env = append(env, "RUNBOX_ONE_SHOT=true")
	}
	if spec.Runtime != "" {
		env = append(env, "RUNBOX_RUNTIME="+spec.Runtime)
	}
	netMode := "bridge"
	if spec.NetworkNone {
		netMode = "none"
	}
	nanoCPUs := int64(spec.CPUs * 1e9)
	if nanoCPUs <= 0 {
		nanoCPUs = 2e9
	}
	memBytes := spec.MemoryMB << 20
	if memBytes <= 0 {
		memBytes = 2048 << 20
	}
	pids := spec.PIDs
	if pids <= 0 {
		pids = 256
	}

	labels := map[string]string{
		"runbox.managed":      "true",
		"runbox.tier":         spec.Tier,
		"runbox.container_id": spec.ContainerID,
	}
	if spec.Scope != "" {
		labels["runbox.scope"] = spec.Scope
	}

	body := map[string]any{
		"Image":      spec.Image,
		"Entrypoint": []string{"/usr/local/bin/tini", "--", "/usr/local/bin/runbox-exec"},
		"Env":        env,
		"Labels":     labels,
		"HostConfig": map[string]any{
			"Binds": []string{
				spec.WorkspaceBind + ":/workspace:rw",
				spec.SocketDirBind + ":/run/runbox-sock:rw",
			},
			"ReadonlyRootfs": true,
			"Tmpfs": map[string]string{
				"/tmp": "rw,exec,nosuid,size=512m",
			},
			"CapDrop":     []string{"ALL"},
			"CapAdd":      []string{"CHOWN", "FOWNER", "SETUID", "SETGID", "DAC_OVERRIDE", "KILL"},
			"SecurityOpt": []string{"no-new-privileges:true"},
			"NetworkMode": netMode,
			"Runtime":     spec.Runtime,
			"NanoCPUs":    nanoCPUs,
			"Memory":      memBytes,
			"PidsLimit":   pids,
		},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if spec.Name != "" {
		q.Set("name", spec.Name)
	}
	createURL := d.baseURL + "/containers/create"
	if len(q) > 0 {
		createURL += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, createURL, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("docker create container failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil || created.ID == "" {
		return "", errors.New("invalid docker create response")
	}

	startReq, err := http.NewRequestWithContext(ctx, http.MethodPost, d.baseURL+"/containers/"+created.ID+"/start", nil)
	if err != nil {
		_ = d.RemoveContainer(context.Background(), created.ID)
		return "", err
	}
	startResp, err := d.http.Do(startReq)
	if err != nil {
		_ = d.RemoveContainer(context.Background(), created.ID)
		return "", err
	}
	defer startResp.Body.Close()
	if startResp.StatusCode != http.StatusNoContent && startResp.StatusCode != http.StatusNotModified {
		msg, _ := io.ReadAll(io.LimitReader(startResp.Body, 4096))
		_ = d.RemoveContainer(context.Background(), created.ID)
		return "", fmt.Errorf("docker start container failed (HTTP %d): %s", startResp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return created.ID, nil
}

// RemoveContainer force-removes a container and ignores already-removed errors.
func (d *DockerClient) RemoveContainer(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, d.baseURL+"/containers/"+url.PathEscape(id)+"?force=true&v=true", nil)
	if err != nil {
		return err
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotFound {
		return nil
	}
	return fmt.Errorf("docker remove container %s returned HTTP %d", id, resp.StatusCode)
}

// ListManagedContainers lists containers created by runboxd for the given scope
// (when non-empty) so stale orphans from an unclean daemon restart can be reaped
// without touching containers belonging to another runboxd root on the same host.
func (d *DockerClient) ListManagedContainers(ctx context.Context, scope ...string) ([]ManagedContainer, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	filters, _ := json.Marshal(map[string][]string{"label": {"runbox.managed=true"}})
	q := url.Values{"all": {"true"}, "filters": {string(filters)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.baseURL+"/containers/json?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("docker list containers returned HTTP %d", resp.StatusCode)
	}
	var rows []struct {
		ID     string            `json:"Id"`
		Labels map[string]string `json:"Labels"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rows); err != nil {
		return nil, err
	}
	wantScope := ""
	if len(scope) > 0 {
		wantScope = scope[0]
	}
	out := make([]ManagedContainer, 0, len(rows))
	for _, r := range rows {
		lblScope := r.Labels["runbox.scope"]
		if wantScope != "" && lblScope != "" && lblScope != wantScope {
			continue
		}
		out = append(out, ManagedContainer{
			DockerID:    r.ID,
			ContainerID: r.Labels["runbox.container_id"],
			Tier:        r.Labels["runbox.tier"],
			Scope:       lblScope,
		})
	}
	return out, nil
}
