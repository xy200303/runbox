package sandbox

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

type routingTransport func(*http.Request) (*http.Response, error)

func (f routingTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func wireResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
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
	client, err := NewClient(ClientOptions{Cluster: true, BaseURL: "https://control.test", Token: "business", Identity: ScopedIdentity("a", "alice"), HTTPClient: &http.Client{Transport: transport}})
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
		c, err := NewClient(ClientOptions{Cluster: true, BaseURL: "https://control.test", Token: "business", Identity: NewIdentity("alice"), HTTPClient: &http.Client{Transport: transport}})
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
	// Dedicated route on Primary origin is accepted and cached.
	dedicated := base.WithIsolation(IsolationDedicated)
	r1, err := dedicated.Resolve(t.Context())
	if err != nil || r1.Isolation != IsolationDedicated {
		t.Fatalf("dedicated resolve failed: %v (%+v)", err, r1)
	}
	r2, err := dedicated.Resolve(t.Context())
	if err != nil || r2.AccessToken != r1.AccessToken || resolves.Load() != 1 {
		t.Fatalf("expected dedicated route cache hit, got resolves=%d", resolves.Load())
	}
	// Stateless ephemeral one-shot routes are never cached across calls.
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
