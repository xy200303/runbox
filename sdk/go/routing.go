package sandbox

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const resolvePath = "/v1/routes/resolve"

// Only metadata is synchronized. In-flight lookups never hold a lock across I/O.
type routeCache struct {
	mu      sync.Mutex
	entries map[string]*routeEntry
}

type routeEntry struct {
	done    chan struct{}
	route   Route
	err     error
	refresh time.Time
}

type workerRequest struct{}

func (c *Client) isDataPath(path string) bool {
	return c.routes != nil && (path == "/mcp" || strings.HasPrefix(path, "/v1/") && path != "/v1/capabilities" && path != resolvePath)
}

// Resolve returns a short-lived Worker route for the bound identity.
// Keep AccessToken on the backend. Use Presign to give a browser one-use file access.
func (c *Client) Resolve(ctx context.Context) (Route, error) {
	if c.routes == nil {
		return Route{}, BadRequest("cluster mode is disabled")
	}
	key, err := c.identity.CanonicalKey()
	if err != nil {
		return Route{}, err
	}
	if err := ctx.Err(); err != nil {
		return Route{}, err
	}
	cache := c.routes
	cache.mu.Lock()
	entry := cache.entries[key]
	if entry == nil || (!entry.refresh.IsZero() && !time.Now().Before(entry.refresh)) {
		entry = &routeEntry{done: make(chan struct{})}
		cache.entries[key] = entry
		go c.fetchRoute(context.WithoutCancel(ctx), key, entry)
	}
	cache.mu.Unlock()
	select {
	case <-ctx.Done():
		return Route{}, ctx.Err()
	case <-entry.done:
		return entry.route, entry.err
	}
}

func (c *Client) fetchRoute(ctx context.Context, key string, entry *routeEntry) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	start := time.Now()
	var route Route
	err := c.doJSON(ctx, http.MethodPost, resolvePath, nil, &route)
	if err == nil {
		u, e := url.Parse(route.Endpoint)
		if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
			route.Endpoint != "https://"+u.Host || route.Endpoint == c.baseURL ||
			route.NodeID == "" || route.AccessToken == "" || strings.ContainsAny(route.AccessToken, " \t\r\n") ||
			route.ExpiresIn <= 0 || route.ExpiresIn > 86400 {
			err = Internal("invalid cluster route")
		}
	}
	cache := c.routes
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if err != nil {
		entry.err = err
		delete(cache.entries, key)
	} else {
		entry.route = route
		ttl := time.Duration(route.ExpiresIn) * time.Second
		entry.refresh = start.Add(ttl - min(ttl/5, 30*time.Second))
		// Keep a bounded set of completed routes without evicting active lookups.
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
	key, _ := c.identity.CanonicalKey()
	cache := c.routes
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if entry := cache.entries[key]; entry != nil && entry.route.AccessToken == token {
		delete(cache.entries, key)
	}
}

// A new route can only replay a bodyless read. Never guess the result of a
// command, a job creation, an upload, or a partially consumed response.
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
