package config

import (
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

const (
	Standalone = "standalone"
	Primary    = "primary"
	Controller = "controller"
	Worker     = "worker"
)

type Cluster struct {
	Role             string
	ControllerURL    string
	AdvertiseURL     string
	JoinToken        string
	RestoreToken     string
	JoinKey          string
	Schedulable      bool
	AllowHTTPCluster bool
}

// Endpoint accepts only a canonical HTTPS origin (or HTTP when allowHTTP is true).
// No userinfo, URL credentials, relative paths or shell metacharacters can be
// part of a generated command.
func Endpoint(raw string) (string, error) {
	return EndpointWithScheme(raw, false)
}

func EndpointWithScheme(raw string, allowHTTP bool) (string, error) {
	u, err := url.Parse(raw)
	invalid := fmt.Errorf("expected an HTTPS origin with a valid host and optional port")
	schemeOK := u != nil && (u.Scheme == "https" || (allowHTTP && u.Scheme == "http"))
	if err != nil || !schemeOK || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || strings.Contains(raw, "#") || (u.EscapedPath() != "" && u.EscapedPath() != "/") || strings.HasSuffix(u.Host, ":") {
		return "", invalid
	}
	host := strings.ToLower(u.Hostname())
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsUnspecified() {
			return "", invalid
		}
		host = ip.String()
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
	} else {
		if len(host) > 253 || strings.Contains(u.Host, "[") {
			return "", invalid
		}
		for _, label := range strings.Split(host, ".") {
			if len(label) == 0 || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
				return "", invalid
			}
			for _, r := range label {
				if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
					return "", invalid
				}
			}
		}
	}
	if u.Port() != "" {
		port, err := strconv.ParseUint(u.Port(), 10, 16)
		if err != nil || port == 0 {
			return "", invalid
		}
		defaultPort := uint64(443)
		if u.Scheme == "http" {
			defaultPort = 80
		}
		if port != defaultPort {
			host += ":" + strconv.Itoa(int(port))
		}
	}
	return u.Scheme + "://" + host, nil
}

func (c Config) validateCluster() error {
	if c.RestoreToken != "" && (c.Role != Worker || c.JoinToken != "" || len(c.RestoreToken) > 512 || !strings.HasPrefix(c.RestoreToken, "rbr_") || strings.ContainsAny(c.RestoreToken, " \t\n\r")) {
		return fmt.Errorf("RUNBOX_RESTORE_TOKEN is for worker recovery only and cannot be combined with RUNBOX_JOIN_TOKEN")
	}
	if c.Role == Standalone {
		if c.ControllerURL != "" || c.AdvertiseURL != "" || c.JoinToken != "" || c.JoinKey != "" {
			return fmt.Errorf("cluster options require a cluster role")
		}
		return nil
	}
	if c.Role != Worker && c.Role != Controller && c.Role != Primary {
		return fmt.Errorf("RUNBOX_ROLE must be standalone, primary, controller or worker")
	}
	if c.AllowAnonymous {
		return fmt.Errorf("anonymous access is unavailable in cluster mode")
	}
	if _, err := EndpointWithScheme(c.ControllerURL, c.AllowHTTPCluster); err != nil {
		return fmt.Errorf("RUNBOX_CONTROLLER_URL: %w", err)
	}
	if c.JoinToken != "" {
		if len(c.JoinToken) > 512 {
			return fmt.Errorf("invalid RUNBOX_JOIN_TOKEN")
		}
		for _, ch := range c.JoinToken {
			if ch < 33 || ch > 126 {
				return fmt.Errorf("invalid RUNBOX_JOIN_TOKEN")
			}
		}
	}
	if c.Role == Controller || c.Role == Primary {
		if c.Role == Controller && c.CgroupRoot != "" {
			return fmt.Errorf("RUNBOX_CGROUP_ROOT belongs on execution nodes only")
		}
		if c.Role == Controller && c.AdvertiseURL != "" {
			return fmt.Errorf("RUNBOX_ADVERTISE_URL is for workers only")
		}
		if c.Role == Primary && c.AdvertiseURL != "" {
			if _, err := EndpointWithScheme(c.AdvertiseURL, c.AllowHTTPCluster); err != nil {
				return fmt.Errorf("RUNBOX_ADVERTISE_URL: %w", err)
			}
		}
		if c.JoinKey != "" {
			key, err := hex.DecodeString(c.JoinKey)
			if err != nil || len(key) != 32 {
				return fmt.Errorf("RUNBOX_JOIN_KEY requires a 32-byte hexadecimal encryption key")
			}
		}
		if c.JoinToken != "" && (c.JoinToken == c.Token || c.JoinToken == c.AdminToken || c.JoinToken == c.JoinKey) {
			return fmt.Errorf("join and service credentials must differ")
		}
		return nil
	}
	if c.Token != "" || c.AdminToken != "" || c.AdminEnabled || c.JoinKey != "" || c.DBDriver != "sqlite" || c.CacheDriver != "memory" {
		return fmt.Errorf("workers require private SQLite state and no management or business credentials")
	}
	endpoint, err := EndpointWithScheme(c.AdvertiseURL, c.AllowHTTPCluster)
	if err != nil {
		return fmt.Errorf("RUNBOX_ADVERTISE_URL: %w", err)
	}
	controller, _ := EndpointWithScheme(c.ControllerURL, c.AllowHTTPCluster)
	if endpoint == controller {
		return fmt.Errorf("worker and controller endpoints must differ")
	}
	return nil
}
