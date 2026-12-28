// Package pool orchestrates shared, dedicated and ephemeral sandbox containers
// via the local Docker Engine API and forwards execution streams over 0700
// bind-mounted UDS on Linux or hijacked Docker Engine vsock streams on
// Windows and macOS (with zero published container TCP ports).
package docker

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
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

// DockerClient talks directly to the Docker Engine REST API over Unix socket,
// Windows named pipe (\\.\pipe\docker_engine), or HTTP(S).
type DockerClient struct {
	baseURL string
	http    *http.Client
	dialRaw func(ctx context.Context) (net.Conn, string, error)
}

func isWindowsNamedPipeEndpoint(ep string) bool {
	return strings.HasPrefix(ep, "npipe://") ||
		strings.HasPrefix(ep, `\\.\pipe\`) ||
		strings.HasPrefix(ep, "//./pipe/")
}

// NewDockerClient connects to a Unix socket path (e.g. /var/run/docker.sock),
// a Windows named pipe (e.g. //./pipe/docker_engine), or an http(s):// URL.
func NewDockerClient(endpoint string) *DockerClient {
	trimmed := strings.TrimSpace(endpoint)
	if trimmed == "" {
		if runtime.GOOS == "windows" {
			trimmed = "//./pipe/docker_engine"
		} else {
			trimmed = "/var/run/docker.sock"
		}
	}
	if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		base := strings.TrimRight(trimmed, "/")
		parsed, _ := url.Parse(base)
		return &DockerClient{
			baseURL: base,
			http:    &http.Client{Timeout: 25 * time.Minute},
			dialRaw: func(ctx context.Context) (net.Conn, string, error) {
				if parsed == nil {
					return nil, "", fmt.Errorf("invalid docker endpoint %q", base)
				}
				hostPort := parsed.Host
				if !strings.Contains(hostPort, ":") {
					if parsed.Scheme == "https" {
						hostPort += ":443"
					} else {
						hostPort += ":80"
					}
				}
				if parsed.Scheme == "https" {
					td := &tls.Dialer{Config: &tls.Config{ServerName: parsed.Hostname()}}
					c, err := td.DialContext(ctx, "tcp", hostPort)
					return c, parsed.Host, err
				}
				var d net.Dialer
				c, err := d.DialContext(ctx, "tcp", hostPort)
				return c, parsed.Host, err
			},
		}
	}
	if isWindowsNamedPipeEndpoint(trimmed) {
		dialPipe := func(ctx context.Context) (net.Conn, error) {
			return dialNamedPipe(ctx, trimmed)
		}
		transport := &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialPipe(ctx)
			},
		}
		return &DockerClient{
			baseURL: "http://docker",
			http:    &http.Client{Transport: transport, Timeout: 25 * time.Minute},
			dialRaw: func(ctx context.Context) (net.Conn, string, error) {
				c, err := dialPipe(ctx)
				return c, "docker", err
			},
		}
	}
	sock := strings.TrimPrefix(trimmed, "unix://")
	dialUnix := func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", sock)
	}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialUnix(ctx)
		},
	}
	return &DockerClient{
		baseURL: "http://docker",
		http:    &http.Client{Transport: transport, Timeout: 25 * time.Minute},
		dialRaw: func(ctx context.Context) (net.Conn, string, error) {
			c, err := dialUnix(ctx)
			return c, "docker", err
		},
	}
}

// DaemonInfo summarizes Docker Engine runtime capabilities and configured mirrors.
type DaemonInfo struct {
	OSType          string
	Runtimes        map[string]bool
	RegistryMirrors []string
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
	UseDockerDial bool
	WorkspaceBind string
	SharedBind    string
	SocketDirBind string
	Runtime       string
	NetworkNone   bool
	NetworkMode   string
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

// IsLocalEngine reports whether this client talks to the host's local Docker
// socket or Windows named pipe (rather than a remote/mock HTTP URL).
func (d *DockerClient) IsLocalEngine() bool {
	return d != nil && d.baseURL == "http://docker"
}

// RollingFallbackImage returns the matching rolling tag (e.g. xy200303/runbox:latest)
// for a pinned official version tag, or "" if none applies.
func RollingFallbackImage(image string) string {
	return rollingFallbackImage(image)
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

// InspectDaemon queries Docker /info for target OSType, OCI runtimes and
// system-configured registry-mirrors.
func (d *DockerClient) InspectDaemon(ctx context.Context) (DaemonInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.baseURL+"/info", nil)
	if err != nil {
		return DaemonInfo{}, err
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return DaemonInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return DaemonInfo{}, fmt.Errorf("docker info returned HTTP %d", resp.StatusCode)
	}
	var payload struct {
		OSType         string         `json:"OSType"`
		Runtimes       map[string]any `json:"Runtimes"`
		RegistryConfig struct {
			Mirrors []string `json:"Mirrors"`
		} `json:"RegistryConfig"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&payload); err != nil {
		return DaemonInfo{}, err
	}
	rt := make(map[string]bool, len(payload.Runtimes))
	for k := range payload.Runtimes {
		rt[k] = true
	}
	var mirrors []string
	for _, m := range payload.RegistryConfig.Mirrors {
		if trimmed := strings.TrimSpace(m); trimmed != "" {
			mirrors = append(mirrors, trimmed)
		}
	}
	return DaemonInfo{
		OSType:          strings.ToLower(strings.TrimSpace(payload.OSType)),
		Runtimes:        rt,
		RegistryMirrors: mirrors,
	}, nil
}

// DetectRuntimes inspects Docker /info and returns registered OCI runtime names.
func (d *DockerClient) DetectRuntimes(ctx context.Context) (map[string]bool, error) {
	info, err := d.InspectDaemon(ctx)
	if err != nil {
		return nil, err
	}
	return info.Runtimes, nil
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

// CreateAndStart launches a zero-port hardened runbox-exec container listening
// exclusively on /run/runbox-sock/exec.sock inside the container.
func (d *DockerClient) CreateAndStart(ctx context.Context, spec ContainerSpec) (string, error) {
	env := []string{
		"RUNBOX_ROOT=/workspace",
		"RUNBOX_TENANT_MODE=" + spec.TenantMode,
		"RUNBOX_CONTAINER_ID=" + spec.ContainerID,
		"RUNBOX_EXEC_SOCKET=/run/runbox-sock/exec.sock",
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
	egressMode := strings.ToLower(strings.TrimSpace(spec.NetworkMode))
	if spec.NetworkNone || egressMode == "none" {
		egressMode = "none"
	} else if egressMode != "full" {
		egressMode = "public_only"
	}
	env = append(env, "RUNBOX_NETWORK_MODE="+egressMode)

	netMode := "bridge"
	if egressMode == "none" {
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
	shmBytes := max(int64(64<<20), min(memBytes/4, int64(1024<<20)))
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

	binds := []string{spec.WorkspaceBind + ":/workspace:rw"}
	if runtime.GOOS == "windows" {
		// Windows creates the directory before Docker can assign its Linux owner.
		env = append(env, "RUNBOX_DESKTOP_BIND=1")
	}
	if spec.SharedBind != "" {
		binds = append(binds, spec.SharedBind+":/runbox/shared:ro")
		env = append(env, "RUNBOX_SHARED_MOUNT=1")
	}
	tmpfs := map[string]string{
		"/tmp": "rw,exec,nosuid,size=512m",
	}
	if spec.UseDockerDial {
		tmpfs["/run/runbox-sock"] = "rw,nosuid,size=16m,mode=700"
	} else {
		binds = append(binds, spec.SocketDirBind+":/run/runbox-sock:rw")
	}

	capAdd := []string{"CHOWN", "FOWNER", "SETUID", "SETGID", "DAC_OVERRIDE", "KILL"}
	if egressMode == "public_only" && !strings.Contains(spec.Runtime, "runsc") {
		// Granted strictly for PID 1 startup egress filtering; runbox-exec permanently drops
		// CAP_NET_ADMIN from all capability sets + bounding set before opening exec.sock.
		capAdd = append(capAdd, "NET_ADMIN")
	}

	hostCfg := map[string]any{
		"Binds":          binds,
		"ReadonlyRootfs": true,
		"Tmpfs":          tmpfs,
		"ShmSize":        shmBytes,
		"CapDrop":        []string{"ALL"},
		"CapAdd":         capAdd,
		"SecurityOpt":    []string{"no-new-privileges:true"},
		"NetworkMode":    netMode,
		"Runtime":        spec.Runtime,
		"NanoCPUs":       nanoCPUs,
		"Memory":         memBytes,
		"PidsLimit":      pids,
	}
	body := map[string]any{
		"Image":      spec.Image,
		"Entrypoint": []string{"/usr/local/bin/tini", "--", "/usr/local/bin/runbox-exec"},
		"Env":        env,
		"Labels":     labels,
		"HostConfig": hostCfg,
		"Healthcheck": map[string]any{
			"Test":        []string{"CMD", "/usr/local/bin/runbox-exec", "-ping", "-socket", "/run/runbox-sock/exec.sock"},
			"Interval":    int64(15 * time.Second),
			"Timeout":     int64(3 * time.Second),
			"StartPeriod": int64(5 * time.Second),
			"Retries":     3,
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

// DialContainerSocket opens a persistent HTTP/WebSocket-capable net.Conn to
// socketPath inside dockerID over Docker Engine's hijacked vsock/named-pipe
// stream (running `runbox-exec --dial <socketPath>` with Tty: false).
func (d *DockerClient) DialContainerSocket(ctx context.Context, dockerID, socketPath string) (net.Conn, error) {
	if d.dialRaw == nil {
		return nil, errors.New("docker raw stream dialer unavailable")
	}
	createPayload, err := json.Marshal(map[string]any{
		"AttachStdin":  true,
		"AttachStdout": true,
		"AttachStderr": true,
		"Tty":          false,
		"Cmd":          []string{"/usr/local/bin/runbox-exec", "--dial", socketPath},
	})
	if err != nil {
		return nil, err
	}
	execReq, err := http.NewRequestWithContext(ctx, http.MethodPost, d.baseURL+"/containers/"+url.PathEscape(dockerID)+"/exec", bytes.NewReader(createPayload))
	if err != nil {
		return nil, err
	}
	execReq.Header.Set("Content-Type", "application/json")
	execResp, err := d.http.Do(execReq)
	if err != nil {
		return nil, err
	}
	defer execResp.Body.Close()
	if execResp.StatusCode != http.StatusCreated {
		msg, _ := io.ReadAll(io.LimitReader(execResp.Body, 4096))
		return nil, fmt.Errorf("docker exec create failed (HTTP %d): %s", execResp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err := json.NewDecoder(execResp.Body).Decode(&created); err != nil || created.ID == "" {
		return nil, errors.New("invalid docker exec create response")
	}

	rawConn, hostHeader, err := d.dialRaw(ctx)
	if err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = rawConn.SetDeadline(deadline)
	} else {
		_ = rawConn.SetDeadline(time.Now().Add(10 * time.Second))
	}

	startBody := []byte(`{"Detach":false,"Tty":false}`)
	upgradeReq := fmt.Sprintf(
		"POST /exec/%s/start HTTP/1.1\r\n"+
			"Host: %s\r\n"+
			"Content-Type: application/json\r\n"+
			"Content-Length: %d\r\n"+
			"Connection: Upgrade\r\n"+
			"Upgrade: tcp\r\n\r\n",
		url.PathEscape(created.ID), hostHeader, len(startBody),
	)
	if _, err := io.WriteString(rawConn, upgradeReq); err != nil {
		_ = rawConn.Close()
		return nil, err
	}
	if _, err := rawConn.Write(startBody); err != nil {
		_ = rawConn.Close()
		return nil, err
	}

	br := bufio.NewReaderSize(rawConn, 32<<10)
	upResp, err := http.ReadResponse(br, &http.Request{Method: http.MethodPost})
	if err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("docker exec start upgrade failed: %w", err)
	}
	if upResp.StatusCode != http.StatusSwitchingProtocols && upResp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(upResp.Body, 4096))
		_ = upResp.Body.Close()
		_ = rawConn.Close()
		return nil, fmt.Errorf("docker exec start returned HTTP %d: %s", upResp.StatusCode, strings.TrimSpace(string(msg)))
	}
	_ = rawConn.SetDeadline(time.Time{})
	return &dockerStdcopyConn{Conn: rawConn, br: br}, nil
}

// dockerStdcopyConn demultiplexes Docker's 8-byte Tty:false stdcopy stdout frames
// on Read while writing raw unframed bytes to stdin on Write.
type dockerStdcopyConn struct {
	net.Conn
	br        *bufio.Reader
	remStdout int
	hdr       [8]byte
}

func (c *dockerStdcopyConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for c.remStdout == 0 {
		if _, err := io.ReadFull(c.br, c.hdr[:]); err != nil {
			return 0, err
		}
		streamType := c.hdr[0]
		frameLen := int(binary.BigEndian.Uint32(c.hdr[4:8]))
		if frameLen < 0 || frameLen > 64<<20 {
			return 0, fmt.Errorf("invalid docker stdcopy frame length %d", frameLen)
		}
		if frameLen == 0 {
			continue
		}
		if streamType == 1 {
			c.remStdout = frameLen
			break
		}
		if _, err := io.CopyN(io.Discard, c.br, int64(frameLen)); err != nil {
			return 0, err
		}
	}
	toRead := len(p)
	if toRead > c.remStdout {
		toRead = c.remStdout
	}
	n, err := c.br.Read(p[:toRead])
	c.remStdout -= n
	return n, err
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

// ContainerExited only reports a confirmed terminal state. Timeouts and daemon errors are inconclusive.
func (d *DockerClient) ContainerExited(ctx context.Context, id string) bool {
	if id == "" {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.baseURL+"/containers/"+url.PathEscape(id)+"/json", nil)
	if err != nil {
		return false
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return true
	}
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var info struct{ State struct{ Status string } }
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&info) != nil {
		return false
	}
	return info.State.Status == "exited" || info.State.Status == "dead"
}
