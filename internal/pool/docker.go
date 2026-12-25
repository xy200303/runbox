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
	"time"
)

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
			http:    &http.Client{Timeout: 10 * time.Minute},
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
		http:    &http.Client{Transport: transport, Timeout: 10 * time.Minute},
	}
}

// ContainerSpec describes one hardened runbox-exec container to launch.
type ContainerSpec struct {
	Name          string
	ContainerID   string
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

// PullImage streams /images/create until Docker finishes downloading layers.
func (d *DockerClient) PullImage(ctx context.Context, image string) error {
	q := url.Values{"fromImage": {image}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.baseURL+"/images/create?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("docker pull %s failed (HTTP %d): %s", image, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64<<10), 2<<20)
	for scanner.Scan() {
		var evt struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(scanner.Bytes(), &evt) == nil && evt.Error != "" {
			return fmt.Errorf("docker pull %s: %s", image, evt.Error)
		}
	}
	return scanner.Err()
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

	body := map[string]any{
		"Image":      spec.Image,
		"Entrypoint": []string{"/usr/local/bin/tini", "--", "/usr/local/bin/runbox-exec"},
		"Env":        env,
		"Labels": map[string]string{
			"runbox.managed":      "true",
			"runbox.tier":         spec.Tier,
			"runbox.container_id": spec.ContainerID,
		},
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

// ListManagedContainers lists all containers created by runboxd so stale orphans
// from an unclean daemon restart can be reaped safely.
func (d *DockerClient) ListManagedContainers(ctx context.Context) ([]ManagedContainer, error) {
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
	out := make([]ManagedContainer, 0, len(rows))
	for _, r := range rows {
		out = append(out, ManagedContainer{
			DockerID:    r.ID,
			ContainerID: r.Labels["runbox.container_id"],
			Tier:        r.Labels["runbox.tier"],
		})
	}
	return out, nil
}
