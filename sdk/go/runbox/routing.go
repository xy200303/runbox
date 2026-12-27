package runbox

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const resolvePath = "/v1/routes/resolve"

type routeCache struct {
	mu        sync.Mutex
	entries   map[string]*routeEntry
	allowHTTP bool
	forced    bool
	direct    bool
	refresh   time.Time
	probe     *routeProbe
}

type routeProbe struct {
	done   chan struct{}
	direct bool
	err    error
}

type routeEntry struct {
	done    chan struct{}
	route   Route
	err     error
	refresh time.Time
}

type workerRequest struct{}

func isSandboxPath(path string) bool {
	return path == "/mcp" || (strings.HasPrefix(path, "/v1/") && path != "/v1/capabilities" && path != resolvePath)
}

func (cache *routeCache) enabled() bool {
	if cache == nil {
		return false
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	return cache.forced || cache.direct
}

func (cache *routeCache) observeLocked(caps *Capabilities) {
	cache.direct = caps != nil && caps.Features["routes"]
	cache.refresh = time.Now().Add(time.Minute)
	if !cache.direct {
		clear(cache.entries)
	}
}

// Client views share discovery. A canceled waiter must not cancel other callers' lookup.
func (c *Client) useWorker(ctx context.Context) (bool, error) {
	cache := c.routes
	if cache == nil || cache.forced {
		return cache != nil, nil
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	cache.mu.Lock()
	if time.Now().Before(cache.refresh) {
		direct := cache.direct
		cache.mu.Unlock()
		return direct, nil
	}
	probe := cache.probe
	if probe == nil {
		probe = &routeProbe{done: make(chan struct{})}
		cache.probe = probe
		go c.discover(context.WithoutCancel(ctx), probe)
	}
	cache.mu.Unlock()
	select {
	case <-ctx.Done():
		return false, ctx.Err()
	case <-probe.done:
		return probe.direct, probe.err
	}
}

func (c *Client) discover(ctx context.Context, probe *routeProbe) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	caps, err := c.fetchCapabilities(ctx)
	if apiErr, ok := err.(*Error); ok && (apiErr.Status == http.StatusNotFound || apiErr.Status == http.StatusMethodNotAllowed) {
		err = nil // Older servers without the capabilities endpoint.
	}
	cache := c.routes
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if err == nil {
		cache.observeLocked(caps)
		probe.direct = cache.direct
	}
	probe.err = err
	cache.probe = nil
	close(probe.done)
}

func (c *Client) routeCacheKey() (string, error) {
	key, err := c.effectiveIdentity().CanonicalKey()
	if err != nil {
		return "", err
	}
	if c.isolation != "" {
		return key + ":" + c.isolation, nil
	}
	return key, nil
}

// Resolve returns a short-lived Worker route for the bound identity in cluster mode.
func (c *Client) Resolve(ctx context.Context) (Route, error) {
	direct, err := c.useWorker(ctx)
	if err != nil {
		return Route{}, err
	}
	if !direct {
		return Route{}, BadRequest("cluster mode is disabled")
	}
	return c.resolveRoute(ctx)
}

func (c *Client) resolveRoute(ctx context.Context) (Route, error) {
	if c.isolation != "" && !ValidIsolation(c.isolation) {
		return Route{}, BadRequest("isolation must be shared, dedicated or ephemeral")
	}
	key, err := c.routeCacheKey()
	if err != nil {
		return Route{}, err
	}
	if err := ctx.Err(); err != nil {
		return Route{}, err
	}
	if c.stateless || c.isolation == IsolationEphemeral {
		reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		return c.requestRoute(reqCtx)
	}
	cache := c.routes
	cache.mu.Lock()
	entry := cache.entries[key]
	owner := entry == nil || (!entry.refresh.IsZero() && !time.Now().Before(entry.refresh))
	if owner {
		entry = &routeEntry{done: make(chan struct{})}
		cache.entries[key] = entry
		go c.fetchRoute(context.WithoutCancel(ctx), key, entry)
	}
	cache.mu.Unlock()
	select {
	case <-ctx.Done():
		return Route{}, ctx.Err()
	case <-entry.done:
		// A policy can make even an unspecified route single use.
		if !owner && entry.err == nil && (entry.route.OneShot || entry.route.Stateless) {
			reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			return c.requestRoute(reqCtx)
		}
		return entry.route, entry.err
	}
}

func (c *Client) requestRoute(ctx context.Context) (Route, error) {
	var body io.Reader
	if c.isolation != "" || c.stateless {
		raw, err := json.Marshal(ResolveRequest{Isolation: c.isolation, Stateless: c.stateless})
		if err != nil {
			return Route{}, Internal(err.Error())
		}
		body = bytes.NewReader(raw)
	}
	var route Route
	if err := c.doJSON(ctx, http.MethodPost, resolvePath, body, &route); err != nil {
		return Route{}, err
	}
	u, e := url.Parse(route.Endpoint)
	validScheme := e == nil && (u.Scheme == "https" || (c.routes.allowHTTP && u.Scheme == "http"))
	sameOrigin := route.Endpoint == c.baseURL && strings.HasPrefix(route.NodeID, "node_primary_")
	if !validScheme || u.Hostname() == "" || u.User != nil ||
		route.Endpoint != u.Scheme+"://"+u.Host || (route.Endpoint == c.baseURL && !sameOrigin) ||
		route.NodeID == "" || route.AccessToken == "" || strings.ContainsAny(route.AccessToken, " \t\r\n") ||
		route.ExpiresIn <= 0 || route.ExpiresIn > 86400 {
		return Route{}, Internal("invalid cluster route")
	}
	return route, nil
}

func (c *Client) fetchRoute(ctx context.Context, key string, entry *routeEntry) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	start := time.Now()
	route, err := c.requestRoute(ctx)
	cache := c.routes
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.entries[key] != entry {
		// A mode change invalidated the cache while this request was in flight.
		entry.route, entry.err = route, err
	} else if err != nil {
		entry.err = err
		delete(cache.entries, key)
	} else if route.OneShot || route.Stateless {
		entry.route = route
		delete(cache.entries, key)
	} else {
		entry.route = route
		ttl := time.Duration(route.ExpiresIn) * time.Second
		entry.refresh = start.Add(ttl - min(ttl/5, 30*time.Second))
		if len(cache.entries) > 4096 {
			for k, v := range cache.entries {
				if k != key && !v.refresh.IsZero() {
					delete(cache.entries, k)
					break
				}
			}
		}
	}
	close(entry.done)
}

func (c *Client) forgetRoute(token string) {
	key, err := c.routeCacheKey()
	if err != nil {
		return
	}
	cache := c.routes
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if entry := cache.entries[key]; entry != nil && entry.route.AccessToken == token {
		delete(cache.entries, key)
	}
}

func (c *Client) sendWorker(req *http.Request, endpoint string) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		response, err := c.doRaw(req)
		if err == nil && response.StatusCode != http.StatusUnauthorized && response.StatusCode != http.StatusServiceUnavailable {
			return response, nil
		}
		c.forgetRoute(strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer "))
		if attempt != 0 || req.Method != http.MethodGet || req.Body != nil || req.Context().Err() != nil {
			return response, err
		}
		if response != nil {
			response.Body.Close()
		}
		next, err := c.newRequest(req.Context(), req.Method, endpoint, nil, "")
		if err != nil {
			return nil, err
		}
		for k, v := range req.Header {
			if k != "Authorization" {
				next.Header[k] = v
			}
		}
		req = next
	}
}
