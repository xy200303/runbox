package router_test

import (
	"github.com/xy200303/runbox/internal/shared/config"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
	"testing"
)

func TestAdminSettingsPolicyAndMonitoring(t *testing.T) {
	ts, biz, _, cfg := newTestServer(t, func(c *config.Config) { c.AdminEnabled = true })
	ctx := t.Context()
	a, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{BaseURL: ts.URL, Token: cfg.Token})
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := a.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seconds := 3600
	settings, err := a.UpdateSettings(ctx, map[string]*int{"retention_seconds": &seconds})
	if err != nil || settings.Effective.RetentionSeconds != seconds {
		t.Fatalf("update: %v %+v", err, settings)
	}
	invalid := -1
	if _, err := a.UpdateSettings(ctx, map[string]*int{"retention_seconds": &invalid}); err == nil {
		t.Fatal("negative retention accepted")
	}
	if preview, err := a.PreviewCleanup(ctx, seconds); err != nil || preview.RetentionSeconds != seconds {
		t.Fatalf("preview %+v %v", preview, err)
	}
	settings, err = a.UpdateSettings(ctx, map[string]*int{"retention_seconds": nil})
	if err != nil || settings.Effective.RetentionSeconds != baseline.Effective.RetentionSeconds {
		t.Fatalf("reset: %v", err)
	}
	if _, err := biz.UploadBytes(ctx, "a.txt", []byte("ok")); err != nil {
		t.Fatal(err)
	}
	key, _ := sandbox.NewIdentity("alice").CanonicalKey()
	page, err := a.BrowseWorkspace(ctx, key, sandbox.DirectoryQuery{})
	if err != nil || len(page.Entries) == 0 {
		t.Fatalf("workspace listing: %+v %v", page, err)
	}
	if _, err := a.BrowseWorkspace(ctx, key, sandbox.DirectoryQuery{Path: "../bad"}); err == nil {
		t.Fatal("accepted unsafe directory")
	}
	insights, err := a.Insights(ctx, sandbox.InsightsQuery{Window: "today", UTCOffset: 480})
	if err != nil || insights.Completed != 0 || insights.Workspaces != 1 || len(insights.Machines) != 1 || !insights.Ready {
		t.Fatalf("invalid insights: %+v %v", insights, err)
	}
	field := "max_identity_concurrency"
	cap := int64(2)
	for _, scope := range []sandbox.PolicyTarget{{}, {Namespace: "tenant"}, {IdentityHash: key}} {
		policy, err := a.UpdatePolicy(ctx, scope, sandbox.PolicyPatch{field: &cap})
		if err != nil || policy.Overrides[field] != cap {
			t.Fatalf("policy %+v: %+v %v", scope, policy, err)
		}
		if _, err := a.UpdatePolicy(ctx, scope, sandbox.PolicyPatch{"unknown": &cap}); err == nil {
			t.Fatal("unknown policy accepted")
		}
		if current, err := a.GetPolicy(ctx, scope); err != nil || current.Overrides[field] != cap {
			t.Fatalf("policy after failure: %+v %v", current, err)
		}
		if _, err := a.UpdatePolicy(ctx, scope, sandbox.PolicyPatch{field: nil}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.Overview(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ListTasks(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if ns, err := a.ListNamespaces(ctx); err != nil || len(ns) == 0 {
		t.Fatalf("namespaces %+v %v", ns, err)
	}
	if page, err := a.ListIdentities(ctx, sandbox.IdentityQuery{Limit: 5}); err != nil || len(page.Identities) != 1 {
		t.Fatalf("identities %+v %v", page, err)
	}
	if audit, err := a.ListAudit(ctx); err != nil || len(audit) == 0 {
		t.Fatalf("audit %+v %v", audit, err)
	}
}
