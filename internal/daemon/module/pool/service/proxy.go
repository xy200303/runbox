package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/shared/docker"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type execIdentity struct {
	Subject     string
	Group       string
	Namespace   string
	UID         int
	Permissions []string
}

// proxyIdleTimeout stays below the executor's server idle timeout so the
// proxy always closes an idle connection first. The transports set no response
// header timeout: a running command must never be cut off by the proxy.
const proxyIdleTimeout = 30 * time.Second

func newSocketTransport(socketPath string) *http.Transport {
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
		MaxIdleConns:          64,
		IdleConnTimeout:       proxyIdleTimeout,
		ExpectContinueTimeout: time.Second,
		DisableCompression:    true,
	}
}

func newDockerExecTransport(docker *docker.DockerClient, dockerID, socketPath string) *http.Transport {
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return docker.DialContainerSocket(ctx, dockerID, socketPath)
		},
		MaxIdleConns:          64,
		IdleConnTimeout:       proxyIdleTimeout,
		ExpectContinueTimeout: time.Second,
		DisableCompression:    true,
	}
}

func newContainerProxy(transport *http.Transport, id execIdentity, onProxyErr func(http.ResponseWriter, *http.Request, error)) *httputil.ReverseProxy {
	target, _ := url.Parse("http://unix")
	return &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Del("X-Runbox-Identity")
			pr.Out.Header.Del("X-Runbox-Namespace")
			pr.Out.Header.Del("X-Runbox-Group")
			pr.Out.Header.Del("X-Runbox-Space")
			pr.Out.Header.Del("X-Runbox-Principal")
			pr.Out.Header.Del("X-Runbox-Isolation")
			pr.Out.Header.Del("X-Runbox-Stateless")
			pr.Out.Header.Set("X-Runbox-Exec-Subject", id.Subject)
			if id.Group != "" {
				pr.Out.Header.Set("X-Runbox-Exec-Group", id.Group)
			} else {
				pr.Out.Header.Del("X-Runbox-Exec-Group")
			}
			if id.Namespace != "" {
				pr.Out.Header.Set("X-Runbox-Exec-Namespace", id.Namespace)
			} else {
				pr.Out.Header.Del("X-Runbox-Exec-Namespace")
			}
			pr.Out.Header.Set("X-Runbox-Exec-UID", strconv.Itoa(id.UID))
			if len(id.Permissions) > 0 {
				pr.Out.Header.Set("X-Runbox-Exec-Permissions", strings.Join(id.Permissions, ","))
			} else {
				pr.Out.Header.Del("X-Runbox-Exec-Permissions")
			}
		},
		ErrorHandler: onProxyErr,
	}
}

func queryContainerJSON(ctx context.Context, client *http.Client, method, path string, reqBody, out any) error {
	var reader io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://unix"+path, reader)
	if err != nil {
		return err
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		var apiErr sandbox.Error
		if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&apiErr) == nil && apiErr.Code != "" {
			if apiErr.Status == 0 {
				apiErr.Status = resp.StatusCode
			}
			return &apiErr
		}
		return sandbox.NewError(resp.StatusCode, "executor_error", "container executor operation failed")
	}
	if out != nil && resp.StatusCode != http.StatusNoContent {
		return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
	}
	return nil
}
