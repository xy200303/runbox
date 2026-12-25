package pool

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"github.com/xy200303/runbox/sdk/go"
)

func newSocketTransport(socketPath string) *http.Transport {
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
		MaxIdleConns:          64,
		IdleConnTimeout:       60 * time.Second,
		ExpectContinueTimeout: time.Second,
		DisableCompression:    true,
	}
}

func newContainerProxy(transport *http.Transport, bearerToken string, onProxyErr func(http.ResponseWriter, *http.Request, error)) *httputil.ReverseProxy {
	target, _ := url.Parse("http://unix")
	return &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host
			pr.Out.Header.Set("Authorization", "Bearer "+bearerToken)
			pr.Out.Header.Del("X-Runbox-Identity")
			pr.Out.Header.Del("X-Runbox-Namespace")
			pr.Out.Header.Del("X-Runbox-Principal")
			pr.Out.Header.Del("X-Runbox-Isolation")
			pr.Out.Header.Del("X-Runbox-Stateless")
		},
		ErrorHandler: onProxyErr,
	}
}

func queryContainerJSON(ctx context.Context, client *http.Client, method, path, controlToken string, reqBody, out any) error {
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
	if controlToken != "" {
		req.Header.Set("Authorization", "Bearer "+controlToken)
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
