package runbox

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAdminWireContracts(t *testing.T) {
	ctx := t.Context()
	var want, body string
	var sent int
	tr := routingTransport(func(r *http.Request) (*http.Response, error) {
		sent++
		got := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/admin/v1/")
		if got != want || !strings.HasPrefix(r.URL.Path, "/admin/v1/") {
			t.Errorf("got %q, want %q", got, want)
		}
		if r.Header.Get("Authorization") != "Bearer ops" || r.Header.Get("X-Runbox-Identity") != "" {
			t.Error("wrong admin credentials")
		}
		if r.Body != nil {
			raw, err := io.ReadAll(r.Body)
			if err != nil || !json.Valid(raw) {
				t.Errorf("bad request JSON: %q", raw)
			}
			if body != "" && !strings.Contains(string(raw), body) {
				t.Errorf("%s body %s missing %s", got, raw, body)
			}
		} else if body != "" {
			t.Errorf("%s missing body", got)
		}
		if want == "GET identities" {
			q := r.URL.Query()
			if q.Get("group") != "blue" || q.Get("namespace") != "tenant" || q.Get("limit") != "7" || q.Get("after") != "cursor" {
				t.Errorf("query %v", q)
			}
			return wireResponse(200, `{"identities":[{"group":"blue","namespace":"tenant"}],"next":"end"}`), nil
		}
		return wireResponse(200, `{}`), nil
	})
	a, err := NewAdminClient(AdminClientOptions{Token: "ops", BaseURL: "https://control.test", HTTPClient: &http.Client{Transport: tr}})
	if err != nil {
		t.Fatal(err)
	}
	expect := func(path string, fields ...string) {
		t.Helper()
		if want != "" && sent != 1 {
			t.Errorf("%s: sent %d", want, sent)
		}
		sent = 0
		want = path
		body = strings.Join(fields, "")
	}
	check := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", want, err)
		}
	}
	g, ns := "blue", "tenant"
	expect("GET openapi.json")
	check(a.OpenAPI(ctx))
	expect("GET groups")
	check(a.ListGroups(ctx))
	expect("POST groups", `"name":"blue"`)
	check(a.CreateGroup(ctx, GroupSpec{Name: g}))
	expect("GET groups/blue")
	check(a.GetGroup(ctx, g))
	expect("PATCH groups/blue")
	check(a.UpdateGroup(ctx, g, GroupPatch{}))
	expect("DELETE groups/blue")
	check(nil, a.DeleteGroup(ctx, g))
	expect("GET tokens")
	check(a.ListTokens(ctx))
	expect("POST tokens", `"name":"blue"`)
	check(a.CreateSpaceToken(ctx, SpaceSpec{Name: g}))
	expect("PATCH tokens/blue")
	check(a.UpdateSpaceToken(ctx, g, SpacePatch{}))
	expect("POST tokens/blue/rotate")
	check(a.RotateToken(ctx, g))
	expect("POST tokens/blue/rotate", `"grace_seconds":30`)
	check(a.RotateTokenWithGrace(ctx, g, 30))
	expect("DELETE tokens/blue")
	check(nil, a.RevokeToken(ctx, g))
	expect("GET audit")
	check(a.ListAudit(ctx))
	expect("POST settings/preview", `"retention_seconds":3600`)
	check(a.PreviewCleanup(ctx, 3600))
	expect("GET settings")
	check(a.GetSettings(ctx))
	expect("PATCH settings", `"max_queue":null`)
	check(a.UpdateSettings(ctx, map[string]*int{"max_queue": nil}))
	expect("GET policies/default")
	check(a.GetPolicy(ctx, PolicyTarget{}))
	expect("GET namespaces/tenant/policy")
	check(a.GetPolicy(ctx, PolicyTarget{Namespace: ns}))
	key, _ := NewIdentity("alice").CanonicalKey()
	expect("PATCH identities/"+key+"/policy", `"max_upload_bytes":null`)
	check(a.UpdatePolicy(ctx, PolicyTarget{IdentityHash: key}, PolicyPatch{"max_upload_bytes": nil}))
	expect("GET overview")
	check(a.Overview(ctx, &ns))
	expect("GET namespaces")
	check(a.ListNamespaces(ctx))
	expect("GET identities")
	page, err := a.ListIdentities(ctx, IdentityQuery{Group: &g, Namespace: &ns, Limit: 7, After: "cursor"})
	if err != nil || len(page.Identities) != 1 || page.Identities[0].Group != g || page.Next != "end" {
		t.Fatalf("page %+v %v", page, err)
	}
	expect("GET tasks")
	check(a.ListTasks(ctx, &ns))
	id := "node_a." + key + "." + strings.Repeat("a", 32)
	expect("POST tasks/" + id + "/stop")
	check(a.StopTask(ctx, id))
	expect("GET cluster/join")
	check(a.GetJoin(ctx))
	on := true
	expect("PATCH cluster/join", `"enabled":true`)
	check(a.UpdateJoin(ctx, JoinUpdate{Enabled: &on}))
	expect("POST cluster/join/reveal")
	check(a.RevealJoin(ctx))
	expect("POST cluster/join/rotate")
	check(a.RotateJoin(ctx))
	expect("GET nodes")
	check(a.ListNodes(ctx))
	expect("POST nodes/node_a/approve")
	check(nil, a.ApproveNode(ctx, "node_a"))
	expect("POST nodes/node_a/drain")
	check(nil, a.DrainNode(ctx, "node_a"))
	expect("POST nodes/node_a/resume")
	check(nil, a.ResumeNode(ctx, "node_a"))
	expect("POST nodes/node_a/migrate", `"target_node_id":"node_b"`)
	check(a.MigrateWorkspaces(ctx, "node_a", WorkspaceMigration{TargetNodeID: "node_b"}))
	expect("DELETE nodes/node_a")
	check(nil, a.RemoveNode(ctx, "node_a"))
	expect("")
	if _, err := a.GetPolicy(ctx, PolicyTarget{IdentityHash: key, Namespace: ns}); err == nil {
		t.Fatal("accepted mixed policy target")
	}
	if _, err := a.StopTask(ctx, "invalid"); err == nil {
		t.Fatal("accepted invalid task")
	}
	if err := a.RemoveNode(ctx, "bad"); err == nil {
		t.Fatal("accepted invalid node")
	}
	if sent != 0 {
		t.Fatal("validation must precede network access")
	}
}
