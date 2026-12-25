package config

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

const (
	ServerRole = "server"
	Worker     = "worker"

	// Compatibility aliases accepted by NormalizeRole and mapped to ServerRole.
	Standalone = "standalone"
	Primary    = "primary"
)

type Cluster struct {
	Role             string
	ControllerURL    string
	AdvertiseURL     string
	JoinToken        string
	Schedulable      bool
	AllowHTTPCluster bool
	requireCluster   bool
}

// IsClusterServer reports whether this server node also acts as a cluster master.
func (c Cluster) IsClusterServer() bool {
	return (c.Role == ServerRole || c.Role == Primary) &&
		(strings.TrimSpace(c.ControllerURL) != "" || strings.TrimSpace(c.AdvertiseURL) != "")
}

// NormalizeRole maps "server", "standalone" and "primary" to ServerRole, and "worker" to Worker.
func NormalizeRole(raw string) (role string, requireCluster bool, err error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", ServerRole, Standalone:
		return ServerRole, false, nil
	case Primary:
		return ServerRole, true, nil
	case Worker:
		return Worker, true, nil
	default:
		return "", false, fmt.Errorf("RUNBOX_ROLE must be server or worker")
	}
}

// Endpoint accepts only a canonical HTTPS origin (or HTTP when allowHTTP is true).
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
	role, reqCluster, err := NormalizeRole(c.Role)
	if err != nil {
		return err
	}
	reqCluster = reqCluster || c.requireCluster

	if role == ServerRole {
		hasClusterOpt := strings.TrimSpace(c.ControllerURL) != "" ||
			strings.TrimSpace(c.AdvertiseURL) != "" ||
			strings.TrimSpace(c.JoinToken) != ""
		if !reqCluster && !hasClusterOpt {
			return nil
		}
		if c.AllowAnonymous {
			return fmt.Errorf("anonymous access is unavailable in cluster mode")
		}
		ctrlRaw := strings.TrimSpace(c.ControllerURL)
		advRaw := strings.TrimSpace(c.AdvertiseURL)
		if ctrlRaw == "" {
			ctrlRaw = advRaw
		}
		if _, err := EndpointWithScheme(ctrlRaw, c.AllowHTTPCluster); err != nil {
			return fmt.Errorf("RUNBOX_CONTROLLER_URL: %w", err)
		}
		if advRaw != "" {
			if _, err := EndpointWithScheme(advRaw, c.AllowHTTPCluster); err != nil {
				return fmt.Errorf("RUNBOX_ADVERTISE_URL: %w", err)
			}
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
			if c.JoinToken == c.Token {
				return fmt.Errorf("join and service credentials must differ")
			}
		}
		return nil
	}

	// Worker role validation
	if c.AllowAnonymous {
		return fmt.Errorf("anonymous access is unavailable in cluster mode")
	}
	if c.Token != "" || c.AdminEnabled || c.DBDriver != "sqlite" || c.CacheDriver != "memory" {
		return fmt.Errorf("workers require private SQLite state and no master or admin credentials")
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
	endpoint, err := EndpointWithScheme(c.AdvertiseURL, c.AllowHTTPCluster)
	if err != nil {
		return fmt.Errorf("RUNBOX_ADVERTISE_URL: %w", err)
	}
	controller, _ := EndpointWithScheme(c.ControllerURL, c.AllowHTTPCluster)
	if endpoint == controller {
		return fmt.Errorf("worker and server endpoints must differ")
	}
	return nil
}
