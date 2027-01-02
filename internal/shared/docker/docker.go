// Package docker manages sandbox images, containers and execution streams via the Docker Engine API.
package docker

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"
)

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

// IsLocalEngine reports whether this client talks to the host's local Docker
// socket or Windows named pipe (rather than a remote/mock HTTP URL).
func (d *DockerClient) IsLocalEngine() bool {
	return d != nil && d.baseURL == "http://docker"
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
