package runbox

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type routingTransport func(*http.Request) (*http.Response, error)

func (f routingTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func wireResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func TestAutomaticWorkerRouting(t *testing.T) {
	var probes, resolutions, writes atomic.Int32
	transport := routingTransport(func(r *http.Request) (*http.Response, error) {
		auth := r.Header.Get("Authorization")
		switch r.URL.Host + r.URL.Path {
		case "server.test/v1/capabilities":
			if r.Method != "GET" || auth != "Bearer business" {
				t.Error("invalid discovery request")
			}
			probes.Add(1)
			return wireResponse(200, `{"role":"server","features":{"routes":true}}`), nil
		case "server.test/v1/routes/resolve":
			if auth != "Bearer business" || r.Header.Get("X-Runbox-Group") != "team" {
				t.Error("missing Server credentials")
			}
			resolutions.Add(1)
			return wireResponse(200, `{"endpoint":"https://node.test","node_id":"node","access_token":"short","expires_in":900}`), nil
		case "node.test/v1/text":
			if r.Method != "PUT" || auth != "Bearer short" || r.Header.Get("X-Runbox-Identity") != "" ||
				r.Header.Get("X-Runbox-Group") != "" || r.Header.Get("X-Runbox-Namespace") != "" {
				t.Error("unexpected Worker credentials")
			}
			writes.Add(1)
			return wireResponse(200, "{}"), nil
		default:
			t.Errorf("unexpected URL %s", r.URL)
			return wireResponse(500, ""), nil
		}
	})
	client, err := NewClient(ClientOptions{BaseURL: "https://server.test", Token: "business", HTTPClient: &http.Client{Transport: transport}})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			view := client.WithIdentity(GroupScopedIdentity("team", "ns", "alice"))
			if err := view.WriteText(t.Context(), fmt.Sprintf("x%d", i), "hello"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if probes.Load() != 1 || resolutions.Load() != 1 || writes.Load() != 12 {
		t.Fatalf("probes=%d resolutions=%d writes=%d", probes.Load(), resolutions.Load(), writes.Load())
	}
}

func TestDiscoveryFailureThenStandalone(t *testing.T) {
	var probes, calls atomic.Int32
	transport := routingTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/v1/capabilities":
			if probes.Add(1) == 1 {
				return wireResponse(503, "{}"), nil
			}
			return wireResponse(200, `{"role":"server","features":{}}`), nil
		case "/v1/transfers":
			if r.Header.Get("X-Runbox-Isolation") != "dedicated" || r.Header.Get("Authorization") != "Bearer business" {
				t.Error("lost standalone request headers")
			}
			calls.Add(1)
			return wireResponse(200, `{"url":"/v1/path?sig=abc"}`), nil
		default:
			t.Errorf("unexpected URL %s", r.URL)
			return wireResponse(500, ""), nil
		}
	})
	c, err := NewClient(ClientOptions{BaseURL: "https://server.test", Token: "business", Identity: NewIdentity("alice"),
		Isolation: IsolationDedicated, HTTPClient: &http.Client{Transport: transport}})
	if err != nil {
		t.Fatal(err)
	}
	req := TransferRequest{Path: "x", Method: "PUT"}
	if _, err := c.Presign(t.Context(), req); err == nil || calls.Load() != 0 {
		t.Fatal("failed discovery must not submit a write")
	}
	for range 2 {
		if u, err := c.Presign(t.Context(), req); err != nil || u != "https://server.test/v1/path?sig=abc" {
			t.Fatalf("standalone presign %q %v", u, err)
		}
	}
	if probes.Load() != 2 || calls.Load() != 2 {
		t.Fatalf("probes=%d calls=%d", probes.Load(), calls.Load())
	}
}

func TestDiscoveryRefreshAndOptOut(t *testing.T) {
	var probes atomic.Int32
	transport := routingTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/v1/capabilities":
			if probes.Add(1) == 1 {
				return wireResponse(404, "{}"), nil
			}
			return wireResponse(200, `{"features":{"routes":true}}`), nil
		case resolvePath:
			return wireResponse(200, `{"node_id":"node","endpoint":"https://node.test","access_token":"short","expires_in":900}`), nil
		case "/v1/text":
			return wireResponse(200, fmt.Sprintf(`{"content":%q}`, r.URL.Host)), nil
		default:
			t.Errorf("unexpected URL %s", r.URL)
			return wireResponse(500, ""), nil
		}
	})
	opts := ClientOptions{BaseURL: "https://server.test", Token: "business", Identity: NewIdentity("alice"),
		HTTPClient: &http.Client{Transport: transport}}
	client, err := NewClient(opts)
	if err != nil {
		t.Fatal(err)
	}
	check := func(c *Client, host string) {
		t.Helper()
		if got, err := c.ReadText(t.Context(), "x", TextRange{}); err != nil || got.Content != host {
			t.Fatalf("expected %s, got %+v err=%v", host, got, err)
		}
	}
	check(client, "server.test")
	client.routes.mu.Lock()
	client.routes.refresh = time.Time{}
	client.routes.mu.Unlock()
	check(client, "node.test")
	opts.DisableDirect = true
	proxy, err := NewClient(opts)
	if err != nil {
		t.Fatal(err)
	}
	check(proxy, "server.test")
	if probes.Load() != 2 {
		t.Fatalf("expected two probes, got %d", probes.Load())
	}
}

func TestClusterRefreshReadOnly(t *testing.T) {
	var resolutions, reads, mutations atomic.Int32
	transport := routingTransport(func(r *http.Request) (*http.Response, error) {
		auth := r.Header.Get("Authorization")
		switch r.URL.Host {
		case "control.test":
			if r.URL.Path != resolvePath || r.Method != "POST" || auth != "Bearer business" || r.Header.Get("X-Runbox-Identity") != "alice" {
				t.Error("wrong controller target or credential")
			}
			n := resolutions.Add(1)
			b, _ := json.Marshal(Route{Endpoint: "https://node.test", NodeID: "worker", AccessToken: fmt.Sprintf("worker-%d", n), ExpiresIn: 900})
			return wireResponse(200, string(b)), nil
		case "node.test":
			if !strings.HasPrefix(auth, "Bearer worker-") || r.Header.Get("X-Runbox-Identity") != "" || r.Header.Get("X-Runbox-Namespace") != "" {
				t.Error("unexpected worker credentials")
			}
			if r.Method == "GET" {
				if reads.Add(1) == 1 {
					return wireResponse(401, "{}"), nil
				}
				return wireResponse(200, `{"content":"ok"}`), nil
			}
			mutations.Add(1)
			return nil, io.ErrUnexpectedEOF
		default:
			t.Error("unexpected origin")
			return nil, io.ErrUnexpectedEOF
		}
	})
	client, err := NewClient(ClientOptions{
		Cluster:    true,
		BaseURL:    "https://control.test",
		Token:      "business",
		Identity:   ScopedIdentity("a", "alice"),
		HTTPClient: &http.Client{Transport: transport},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := client.ReadText(t.Context(), "x", TextRange{}); err != nil || res.Content != "ok" || reads.Load() != 2 || resolutions.Load() != 2 {
		t.Fatal("expected one refresh", err)
	}
	for _, id := range []Identity{ScopedIdentity("b", "alice"), NewIdentity("alice"), client.identity} {
		if _, err := client.WithIdentity(id).Resolve(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if resolutions.Load() != 4 {
		t.Fatal("identity cache scope")
	}
	if _, err := client.Run(t.Context(), ExecRequest{Command: "echo ok"}); err == nil {
		t.Fatal("expected lost response")
	}
	if err := client.WriteText(t.Context(), "x", "ok"); err == nil {
		t.Fatal("expected lost response")
	}
	if mutations.Load() != 2 {
		t.Fatal("a mutation was replayed")
	}
}

func TestRejectUnsafeRoute(t *testing.T) {
	for _, endpoint := range []string{"http://worker.test", "https://worker.test/path", "https://other@worker.test", "https://worker.test?next=1", "https://control.test"} {
		transport := routingTransport(func(r *http.Request) (*http.Response, error) {
			b, _ := json.Marshal(Route{Endpoint: endpoint, AccessToken: "worker", NodeID: "node", ExpiresIn: 900})
			return wireResponse(200, string(b)), nil
		})
		c, err := NewClient(ClientOptions{
			Cluster:    true,
			BaseURL:    "https://control.test",
			Token:      "business",
			Identity:   NewIdentity("alice"),
			HTTPClient: &http.Client{Transport: transport},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Resolve(t.Context()); err == nil {
			t.Errorf("accepted %s", endpoint)
		}
	}
}

func TestPrimaryOriginIsolationAndOneShotUncached(t *testing.T) {
	var resolves atomic.Int32
	transport := routingTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != resolvePath {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		var req ResolveRequest
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&req)
		}
		n := resolves.Add(1)
		route := Route{
			Endpoint:    "https://control.test",
			NodeID:      "node_primary_0123456789ab",
			Isolation:   req.Isolation,
			OneShot:     req.Isolation == IsolationEphemeral || req.Stateless,
			Stateless:   req.Stateless,
			AccessToken: fmt.Sprintf("tok-%d", n),
			ExpiresIn:   900,
		}
		b, _ := json.Marshal(route)
		return wireResponse(200, string(b)), nil
	})
	base, err := NewClient(ClientOptions{
		Cluster:    true,
		BaseURL:    "https://control.test",
		Token:      "business",
		Identity:   NewIdentity("alice"),
		HTTPClient: &http.Client{Transport: transport},
	})
	if err != nil {
		t.Fatal(err)
	}
	dedicated := base.WithIsolation(IsolationDedicated)
	r1, err := dedicated.Resolve(t.Context())
	if err != nil || r1.Isolation != IsolationDedicated {
		t.Fatalf("dedicated resolve failed: %v (%+v)", err, r1)
	}
	r2, err := dedicated.Resolve(t.Context())
	if err != nil || r2.AccessToken != r1.AccessToken || resolves.Load() != 1 {
		t.Fatalf("expected dedicated route cache hit, got resolves=%d", resolves.Load())
	}
	stateless := base.WithStatelessEphemeral()
	s1, err := stateless.Resolve(t.Context())
	if err != nil || !s1.OneShot || !s1.Stateless {
		t.Fatalf("stateless resolve failed: %v (%+v)", err, s1)
	}
	s2, err := stateless.Resolve(t.Context())
	if err != nil || s2.AccessToken == s1.AccessToken || resolves.Load() != 3 {
		t.Fatalf("expected fresh one-shot token, got %s vs %s (resolves=%d)", s1.AccessToken, s2.AccessToken, resolves.Load())
	}
}

func TestRouteConcurrencyContract(t *testing.T) {
	data, err := os.ReadFile("../../testdata/routes.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string
		Request  ResolveRequest
		Response Route
		Count    int
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			var requests atomic.Int32
			tr := routingTransport(func(r *http.Request) (*http.Response, error) {
				var got ResolveRequest
				if r.Body != nil {
					if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
						return nil, err
					}
				}
				if got.Isolation != tc.Request.Isolation || got.Stateless != tc.Request.Stateless || len(got.RequiredFeatures) != 0 || r.URL.Path != resolvePath {
					t.Errorf("unexpected request %s %+v", r.URL.Path, got)
				}
				n := requests.Add(1)
				time.Sleep(30 * time.Millisecond)
				route := tc.Response
				route.Endpoint = "https://worker.test"
				route.NodeID = "worker"
				route.ExpiresIn = 900
				route.AccessToken = fmt.Sprintf("token-%d", n)
				data, _ := json.Marshal(route)
				return wireResponse(200, string(data)), nil
			})
			client, err := NewClient(ClientOptions{Cluster: true, BaseURL: "https://control.test", Token: "business", Identity: NewIdentity("alice"), Isolation: tc.Request.Isolation, Stateless: tc.Request.Stateless, HTTPClient: &http.Client{Transport: tr}})
			if err != nil {
				t.Fatal(err)
			}
			ch := make(chan string, 8)
			for range 8 {
				go func() {
					r, err := client.Resolve(t.Context())
					if err != nil {
						t.Error(err)
					}
					ch <- r.AccessToken
				}()
			}
			unique := map[string]bool{}
			for range 8 {
				unique[<-ch] = true
			}
			if len(unique) != tc.Count || int(requests.Load()) != tc.Count {
				t.Fatalf("tokens %d requests %d", len(unique), requests.Load())
			}
		})
	}
}
