package router_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	clusterservice "github.com/xy200303/runbox/internal/daemon/module/cluster/service"
	"github.com/xy200303/runbox/internal/shared/config"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func TestExplicitGroupsMultiTenantNamespacesAndWebSessionJWT(t *testing.T) {
	ts, _, _, cfg := newTestServer(t, func(c *config.Config) {
		c.AdminEnabled = true
		c.AdminUIEnabled = true
	})
	ctx := context.Background()

	adm, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{
		BaseURL: ts.URL,
		Token:   cfg.Token,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Even superadmin targeting an uncreated group gets 404 group_not_found.
	uncreatedClient, err := sandbox.NewClient(sandbox.ClientOptions{
		BaseURL:  ts.URL,
		Token:    cfg.Token,
		Identity: sandbox.GroupScopedIdentity("uni-agent", "tenant_a", "alice"),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = uncreatedClient.Run(ctx, sandbox.ExecRequest{Command: echoCommand("hello")})
	var apiErr *sandbox.Error
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound || apiErr.Code != "group_not_found" {
		t.Fatalf("expected 404 group_not_found for uncreated group, got err=%v", err)
	}

	// 2. Superadmin creates two explicit business groups.
	uniGrp, err := adm.CreateGroup(ctx, sandbox.GroupSpec{
		Name:        "uni-agent",
		Description: "通用智能体沙箱组",
		NetworkMode: sandbox.GroupNetworkPublicOnly,
		MemoryMB:    2048,
	})
	if err != nil || uniGrp.Name != "uni-agent" || uniGrp.NetworkMode != sandbox.GroupNetworkPublicOnly {
		t.Fatalf("CreateGroup uni-agent failed: %+v err=%v", uniGrp, err)
	}
	if _, err := adm.CreateGroup(ctx, sandbox.GroupSpec{
		Name:        "leap-crm",
		Description: "CRM 离线报表组",
		NetworkMode: sandbox.GroupNetworkNone,
	}); err != nil {
		t.Fatalf("CreateGroup leap-crm failed: %v", err)
	}

	// 3. Issue structured rb_<8hex>_<secret> group_runner and group_admin tokens.
	runnerCred, err := adm.CreateToken(ctx, sandbox.TokenGrant{
		Label:  "uni-runner",
		Role:   sandbox.RoleGroupRunner,
		Groups: []string{"uni-agent"},
	})
	if err != nil || !strings.HasPrefix(runnerCred.Token, "rb_") || !strings.HasPrefix(runnerCred.TokenPreview, "rb_") {
		t.Fatalf("CreateToken group_runner failed: %+v err=%v", runnerCred, err)
	}

	groupAdminCred, err := adm.CreateToken(ctx, sandbox.TokenGrant{
		Label:  "uni-admin",
		Role:   sandbox.RoleGroupAdmin,
		Groups: []string{"uni-agent"},
	})
	if err != nil {
		t.Fatalf("CreateToken group_admin failed: %v", err)
	}

	// 4. Multi-tenant namespaces inside the same group are freely isolated without hard-locking namespace == group.
	tenantAClient, err := sandbox.NewClient(sandbox.ClientOptions{
		BaseURL:  ts.URL,
		Token:    runnerCred.Token,
		Identity: sandbox.ScopedIdentity("tenant_a", "alice"), // omits Group -> auto-resolves to uni-agent!
	})
	if err != nil {
		t.Fatal(err)
	}
	tenantBClient, err := sandbox.NewClient(sandbox.ClientOptions{
		BaseURL:  ts.URL,
		Token:    runnerCred.Token,
		Identity: sandbox.GroupScopedIdentity("uni-agent", "tenant_b", "alice"),
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := tenantAClient.UploadBytes(ctx, "note.txt", []byte("from-tenant-a")); err != nil {
		t.Fatalf("tenant_a upload failed: %v", err)
	}
	if _, err := tenantBClient.UploadBytes(ctx, "note.txt", []byte("from-tenant-b")); err != nil {
		t.Fatalf("tenant_b upload failed: %v", err)
	}

	gotA, err := tenantAClient.ReadPath(ctx, sandbox.Identity{}, "note.txt")
	if err != nil || string(gotA) != "from-tenant-a" {
		t.Fatalf("tenant_a read mismatch: %q err=%v", gotA, err)
	}
	gotB, err := tenantBClient.ReadPath(ctx, sandbox.Identity{}, "note.txt")
	if err != nil || string(gotB) != "from-tenant-b" {
		t.Fatalf("tenant_b read mismatch: %q err=%v", gotB, err)
	}

	// Default group tenant_a/alice must NOT see uni-agent tenant_a/alice's file.
	defaultTenantAClient, err := sandbox.NewClient(sandbox.ClientOptions{
		BaseURL:  ts.URL,
		Token:    cfg.Token,
		Identity: sandbox.ScopedIdentity("tenant_a", "alice"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := defaultTenantAClient.ReadPath(ctx, sandbox.Identity{}, "note.txt"); err == nil {
		t.Fatal("default group unexpectedly shared workspace with uni-agent group")
	}

	// Cross-group access by uni-agent runner to leap-crm must be rejected with 403.
	crossGroupClient, err := sandbox.NewClient(sandbox.ClientOptions{
		BaseURL:  ts.URL,
		Token:    runnerCred.Token,
		Identity: sandbox.GroupScopedIdentity("leap-crm", "tenant_a", "alice"),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = crossGroupClient.Run(ctx, sandbox.ExecRequest{Command: echoCommand("nope")})
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusForbidden {
		t.Fatalf("expected 403 forbidden for cross-group access, got %v", err)
	}

	// 5. Admin login: group_runner denied (403); group_admin receives HttpOnly JWT cookie.
	loginReq := func(tok string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/admin/v1/session", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Origin", ts.URL)
		resp, reqErr := http.DefaultClient.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		return resp
	}

	rResp := loginReq(runnerCred.Token)
	rResp.Body.Close()
	if rResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected group_runner Admin login 403, got %d", rResp.StatusCode)
	}

	gaResp := loginReq(groupAdminCred.Token)
	defer gaResp.Body.Close()
	if gaResp.StatusCode != http.StatusOK {
		t.Fatalf("expected group_admin Admin login 200, got %d", gaResp.StatusCode)
	}
	var sessionCookie *http.Cookie
	for _, ck := range gaResp.Cookies() {
		if ck.Name == "runbox_session" || ck.Name == "__Host-runbox" {
			sessionCookie = ck
			break
		}
	}
	if sessionCookie == nil || !sessionCookie.HttpOnly {
		t.Fatalf("expected HttpOnly JWT session cookie, got cookies=%+v", gaResp.Cookies())
	}

	// Authenticated GET /admin/v1/groups via JWT cookie returns only uni-agent.
	gReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/admin/v1/groups", nil)
	gReq.AddCookie(sessionCookie)
	gResp, err := http.DefaultClient.Do(gReq)
	if err != nil {
		t.Fatal(err)
	}
	var gPayload struct {
		Groups []sandbox.GroupInfo `json:"groups"`
	}
	_ = json.NewDecoder(gResp.Body).Decode(&gPayload)
	gResp.Body.Close()
	if gResp.StatusCode != http.StatusOK || len(gPayload.Groups) != 1 || gPayload.Groups[0].Name != "uni-agent" {
		t.Fatalf("expected group_admin to see only uni-agent, got status=%d groups=%+v", gResp.StatusCode, gPayload.Groups)
	}

	groupAdmin, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{BaseURL: ts.URL, Token: groupAdminCred.Token})
	if err != nil {
		t.Fatal(err)
	}
	key, _ := sandbox.GroupScopedIdentity("uni-agent", "tenant_a", "alice").CanonicalKey()
	if err := groupAdmin.UploadWorkspaceFile(ctx, key, "shared.txt", strings.NewReader("group"), -1); err != nil {
		t.Fatal(err)
	}
	if got, err := tenantAClient.ReadPath(ctx, sandbox.Identity{}, "shared.txt"); err != nil || string(got) != "group" {
		t.Fatalf("group upload mismatch: %v", err)
	}
	if _, err := tenantBClient.ReadPath(ctx, sandbox.Identity{}, "shared.txt"); err == nil {
		t.Fatal("admin upload crossed tenant boundary")
	}
	download, err := groupAdmin.PresignWorkspaceFile(ctx, key, sandbox.WorkspaceTransferRequest{Method: "GET", Path: "shared.txt"})
	if err != nil {
		t.Fatal(err)
	}

	// Revocation invalidates both the live JWT cookie and unused download URL.
	if err := adm.RevokeToken(ctx, groupAdminCred.ID); err != nil {
		t.Fatalf("RevokeToken failed: %v", err)
	}
	downloadResp, err := http.Get(download)
	if err != nil {
		t.Fatal("download transport error")
	}
	downloadResp.Body.Close()
	if downloadResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked download returned %d", downloadResp.StatusCode)
	}
	sReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/admin/v1/session", nil)
	sReq.AddCookie(sessionCookie)
	sResp, err := http.DefaultClient.Do(sReq)
	if err != nil {
		t.Fatal(err)
	}
	sResp.Body.Close()
	if sResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected revoked token's JWT session to fail with 401 immediately, got %d", sResp.StatusCode)
	}
}

func TestEphemeralSecretsScrubbingAndThreadClamping(t *testing.T) {
	_, client, _, _ := newTestServer(t, nil)
	ctx := context.Background()

	var cmd string
	if runtime.GOOS == "windows" {
		cmd = "echo key=%SECRET_API_KEY% threads=%OPENBLAS_NUM_THREADS%"
	} else {
		cmd = `printf 'key=%s threads=%s\n' "$SECRET_API_KEY" "$OPENBLAS_NUM_THREADS"`
	}

	res, err := client.Run(ctx, sandbox.ExecRequest{
		Command: cmd,
		Secrets: map[string]string{
			"SECRET_API_KEY": "sk-live-ultra-secret-9988",
		},
		Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("Run with Secrets failed: %v", err)
	}
	if strings.Contains(res.Stdout, "sk-live-ultra-secret-9988") {
		t.Fatalf("secret leaked into stdout without scrubbing: %q", res.Stdout)
	}
	if !strings.Contains(res.Stdout, "key=***") {
		t.Fatalf("expected secret value masked to ***, got stdout=%q", res.Stdout)
	}
	if !strings.Contains(res.Stdout, "threads=2") {
		t.Fatalf("expected scientific thread clamping OPENBLAS_NUM_THREADS=2, got stdout=%q", res.Stdout)
	}
}

func TestClusterSDKDirectAndTransparentForwarding(t *testing.T) {
	pCfg := config.Defaults()
	pCfg.Role = config.ServerRole
	pCfg.Root = t.TempDir()
	pCfg.Token = "cluster-root-token"
	pCfg.AdminEnabled = true
	pCfg.AllowMissingCapabilities = true
	pCfg.AllowHTTPCluster = true
	pCfg.Schedulable = false // Force placement onto the remote Worker node!

	pStack := openTestStack(t, pCfg, true)
	defer pStack.Close()

	var pHandler http.Handler
	var proxied, probes, resolutions atomic.Int32
	pHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/capabilities":
			probes.Add(1)
		case "/v1/routes/resolve":
			resolutions.Add(1)
		case "/v1/path", "/v1/exec":
			proxied.Add(1)
		}
		pHandler.ServeHTTP(w, r)
	}))
	defer pHTTP.Close()

	pCfg.ControllerURL = pHTTP.URL
	pCfg.AdvertiseURL = pHTTP.URL
	pStack.server.SetAdvertiseURL(pHTTP.URL)

	pCtrl, err := clusterservice.OpenController(pStack.clusterDB, pStack.tokens, pStack.cache, pStack.policy, pCfg.Cluster, filepath.Join(pCfg.Root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	pStack.server.BindController(pCtrl)
	pHandler = pStack.server.Handler()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	adm, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{
		BaseURL: pHTTP.URL,
		Token:   pCfg.Token,
	})
	if err != nil {
		t.Fatal(err)
	}
	joinSecret, err := adm.RevealJoin(ctx)
	if err != nil {
		t.Fatal(err)
	}

	wCfg := config.Defaults()
	wCfg.Role = config.Worker
	wCfg.Root = t.TempDir()
	wCfg.AllowMissingCapabilities = true
	wCfg.AllowHTTPCluster = true
	wCfg.ControllerURL = pHTTP.URL
	wCfg.JoinToken = joinSecret.Token

	wStack := openTestStack(t, wCfg, false)
	defer wStack.Close()

	var wHandler http.Handler
	wHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wHandler.ServeHTTP(w, r)
	}))
	defer wHTTP.Close()
	wCfg.AdvertiseURL = wHTTP.URL
	wStack.server.SetAdvertiseURL(wHTTP.URL)
	wHandler = wStack.server.Handler()

	workerNode, err := clusterservice.OpenWorker(
		ctx,
		wStack.clusterDB,
		wStack.host,
		wStack.identities,
		wStack.policy,
		wCfg,
		wStack.server.Features(),
	)
	if err != nil {
		t.Fatal(err)
	}
	wStack.server.BindWorker(workerNode)

	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		_ = workerNode.Run(ctx, nil)
	}()
	defer func() {
		cancel()
		<-workerDone
	}()

	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		nodes, nErr := adm.ListNodes(ctx)
		if nErr == nil && len(nodes) == 1 && nodes[0].Status == "ready" {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}

	if _, err := adm.CreateGroup(ctx, sandbox.GroupSpec{Name: "uni-agent"}); err != nil {
		t.Fatal(err)
	}
	subCred, err := adm.CreateToken(ctx, sandbox.TokenGrant{
		Label:  "cluster-sdk-runner",
		Role:   sandbox.RoleGroupRunner,
		Groups: []string{"uni-agent"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Without explicit HTTP permission the SDK must stay on the configured origin.
	stdClient, err := sandbox.NewClient(sandbox.ClientOptions{
		BaseURL:  pHTTP.URL,
		Token:    subCred.Token,
		Identity: sandbox.GroupScopedIdentity("uni-agent", "tenant_x", "bob"),
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := stdClient.UploadBytes(ctx, "hello.txt", []byte("cluster-transparent")); err != nil {
		t.Fatalf("UploadBytes via Primary transparent forwarding failed: %v", err)
	}
	execRes, err := stdClient.Run(ctx, sandbox.ExecRequest{
		Command: catCommand("hello.txt"),
		Timeout: 5 * time.Second,
	})
	if err != nil || !strings.Contains(execRes.Stdout, "cluster-transparent") {
		t.Fatalf("Run via Primary transparent forwarding failed: res=%+v err=%v", execRes, err)
	}
	readBack, err := stdClient.ReadPath(ctx, sandbox.Identity{}, "hello.txt")
	if err != nil || string(readBack) != "cluster-transparent" {
		t.Fatalf("ReadPath via Primary transparent forwarding failed: got=%q err=%v", readBack, err)
	}
	if proxied.Load() != 3 || probes.Load() != 0 {
		t.Fatalf("unexpected HTTP fallback: proxied=%d probes=%d", proxied.Load(), probes.Load())
	}
	// The test cluster uses plain HTTP. Only allow that transport, without forcing cluster mode.
	auto, err := sandbox.NewClient(sandbox.ClientOptions{
		BaseURL: pHTTP.URL, Token: subCred.Token, AllowHTTPCluster: true,
		Identity: sandbox.GroupScopedIdentity("uni-agent", "tenant_x", "bob"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := auto.UploadBytes(ctx, "direct.txt", []byte("direct-worker")); err != nil {
		t.Fatal(err)
	}
	out, err := auto.Run(ctx, sandbox.ExecRequest{Command: catCommand("direct.txt"), Timeout: 5 * time.Second})
	if err != nil || !strings.Contains(out.Stdout, "direct-worker") {
		t.Fatalf("direct exec: %+v err=%v", out, err)
	}
	data, err := auto.ReadPath(ctx, sandbox.Identity{}, "direct.txt")
	if err != nil || string(data) != "direct-worker" {
		t.Fatalf("direct download: %q err=%v", data, err)
	}
	if proxied.Load() != 3 || probes.Load() != 1 || resolutions.Load() != 1 {
		t.Fatalf("expected direct traffic: proxied=%d probes=%d resolutions=%d", proxied.Load(), probes.Load(), resolutions.Load())
	}

	group := "other-team"
	if _, err := adm.CreateGroup(ctx, sandbox.GroupSpec{Name: group}); err != nil {
		t.Fatal(err)
	}
	second, err := sandbox.NewClient(sandbox.ClientOptions{BaseURL: pHTTP.URL, Token: pCfg.Token, AllowHTTPCluster: true, Identity: sandbox.GroupScopedIdentity(group, "tenant_x", "bob")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := second.UploadBytes(ctx, "other.txt", []byte("two")); err != nil {
		t.Fatal(err)
	}
	for _, g := range []string{"uni-agent", group} {
		ns, err := adm.ListNamespacesForGroup(ctx, &g)
		if err != nil || len(ns) != 1 || ns[0].Identities != 1 || ns[0].Group != g || ns[0].Namespace != "tenant_x" {
			t.Fatalf("%s namespace counts: %+v %v", g, ns, err)
		}
		page, err := adm.ListIdentities(ctx, sandbox.IdentityQuery{Group: &g, Limit: 1})
		if err != nil || len(page.Identities) != 1 || page.Identities[0].Group != g || page.Next != "" {
			t.Fatalf("%s identity page: %+v %v", g, page, err)
		}
	}
}
