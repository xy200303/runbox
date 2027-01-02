package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"
)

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
