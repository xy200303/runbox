package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/auth"
	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/infrastructure/cache"
	"github.com/xy200303/runbox/internal/node"
	"github.com/xy200303/runbox/internal/runner"
	"github.com/xy200303/runbox/sdk/go"
)

func TestSQLiteZeroDepClusterAndP2PWorkspaceMigration(t *testing.T) {
	// 1. Start Primary Host (SQLite + Memory Cache + Schedulable=true, zero Postgres/Redis!)
	pCfg := config.Defaults()
	pCfg.Role = config.Primary
	pCfg.Root = t.TempDir()
	pCfg.Token = "cluster-business-token"
	pCfg.AdminEnabled = true
	pCfg.AdminToken = "cluster-admin-token"
	pCfg.AllowMissingCapabilities = true
	pCfg.AllowHTTPCluster = true
	pCfg.Schedulable = true

	pRunner, err := runner.Open(pCfg.Runner, pCfg.Persistence, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pRunner.Close()

	stateDir := filepath.Join(pCfg.Root, "state")
	pTokens, err := auth.Open(pRunner.State().DB(), auth.Bootstrap{
		BusinessToken: pCfg.Token,
		AdminEnabled:  true,
		AdminToken:    pCfg.AdminToken,
		StateDir:      stateDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	pMem := cache.Memory()
	defer pMem.Close()

	// Start listener first so we know Primary's dynamic HTTP URL.
	var pHandler http.Handler
	pHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pHandler.ServeHTTP(w, r)
	}))
	defer pHTTP.Close()

	pCfg.ControllerURL = pHTTP.URL
	pCfg.AdvertiseURL = pHTTP.URL

	pCtrl, err := node.OpenController(pRunner.State().DB(), pMem, pRunner.Settings(), pCfg.Cluster, stateDir)
	if err != nil {
		t.Fatalf("OpenController on SQLite: %v", err)
	}
	pSrv := New(pCfg, pRunner, pTokens, pMem, nil)
	pSrv.BindController(pRunner.State(), pRunner.Settings(), pCtrl)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	localNode, err := pCtrl.EnableLocalNode(ctx, pCfg.AdvertiseURL, true, pRunner, nil, pSrv.Features(), pCfg.Root, pCfg.Version)
	if err != nil {
		t.Fatalf("EnableLocalNode: %v", err)
	}
	pSrv.BindLocalNode(localNode)
	pHandler = pSrv.Handler()
	localDone := make(chan struct{})
	go func() {
		defer close(localDone)
		localNode.Run(ctx, nil)
	}()
	defer func() {
		cancel()
		<-localDone
	}()

	pAdminHTTP := httptest.NewServer(pSrv.AdminHandler())
	defer pAdminHTTP.Close()

	adm, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{
		BaseURL: pAdminHTTP.URL,
		Token:   "cluster-admin-token",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Reveal auto-generated Join Token from Primary!
	joinSecret, err := adm.RevealJoin(ctx)
	if err != nil {
		t.Fatalf("RevealJoin: %v", err)
	}

	// 2. Start a second Worker Host (also local SQLite!) and join it to Primary!
	wCfg := config.Defaults()
	wCfg.Role = config.Worker
	wCfg.Root = t.TempDir()
	wCfg.AllowMissingCapabilities = true
	wCfg.AllowHTTPCluster = true
	wCfg.ControllerURL = pHTTP.URL
	wCfg.JoinToken = joinSecret.Token

	wRunner, err := runner.Open(wCfg.Runner, wCfg.Persistence, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer wRunner.Close()

	var wHandler http.Handler
	wHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wHandler.ServeHTTP(w, r)
	}))
	defer wHTTP.Close()
	wCfg.AdvertiseURL = wHTTP.URL

	wMem := cache.Memory()
	defer wMem.Close()
	wSrv := New(wCfg, wRunner, nil, wMem, nil)
	wHandler = wSrv.Handler()
	workerNode, err := wSrv.RegisterWorker(ctx, wCfg)
	if err != nil {
		t.Fatalf("RegisterWorker against SQLite Primary: %v", err)
	}
	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		_ = workerNode.Run(ctx, nil)
	}()
	defer func() {
		cancel()
		<-workerDone
	}()

	// Wait until both nodes (Primary local node + joined Worker node) are ready!
	var workerID string
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		nodes, nErr := adm.ListNodes(ctx)
		if nErr == nil && len(nodes) == 2 {
			readyCount := 0
			for _, n := range nodes {
				if n.Status == "ready" {
					readyCount++
				}
				if !n.Local {
					workerID = n.ID
				}
			}
			if readyCount == 2 && workerID != "" {
				break
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	nodes, err := adm.ListNodes(ctx)
	if err != nil || len(nodes) != 2 || workerID == "" {
		t.Fatalf("expected 2 ready nodes in SQLite cluster, got nodes=%+v err=%v", nodes, err)
	}

	// 3. Resolve route for (acme, alice), upload file directly to assigned host, then P2P migrate to the other host!
	resolveReq, _ := http.NewRequest(http.MethodPost, pHTTP.URL+"/v1/routes/resolve", nil)
	resolveReq.Header.Set("Authorization", "Bearer cluster-business-token")
	resolveReq.Header.Set("X-Runbox-Identity", "alice")
	resolveReq.Header.Set("X-Runbox-Namespace", "acme")
	resp, err := http.DefaultClient.Do(resolveReq)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("resolve failed: resp=%v err=%v", resp, err)
	}
	var initialRoute sandbox.Route
	_ = json.NewDecoder(resp.Body).Decode(&initialRoute)
	resp.Body.Close()

	// Upload a file using the short-lived Worker JWT directly to initialRoute.Endpoint!
	putReq, _ := http.NewRequest(http.MethodPut, initialRoute.Endpoint+"/v1/path?path=project/hello.txt", bytes.NewBufferString("migrated-payload\n"))
	putReq.Header.Set("Authorization", "Bearer "+initialRoute.AccessToken)
	putReq.Header.Set("Content-Type", "application/octet-stream")
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil || putResp.StatusCode != http.StatusCreated {
		t.Fatalf("upload to assigned node failed: resp=%v err=%v", putResp, err)
	}
	putResp.Body.Close()

	// Pick the OTHER node as P2P migration destination!
	targetID := localNode.NodeID()
	if initialRoute.NodeID == localNode.NodeID() {
		targetID = workerID
	}
	aliceKey, _ := sandbox.ScopedIdentity("acme", "alice").CanonicalKey()
	migRes, err := adm.MigrateWorkspaces(ctx, initialRoute.NodeID, sandbox.WorkspaceMigration{
		TargetNodeID: targetID,
		IdentityHash: aliceKey,
	})
	if err != nil {
		t.Fatalf("MigrateWorkspaces P2P failed: %v", err)
	}
	if migRes.Moved != 1 || migRes.TargetNodeID != targetID || migRes.Bytes <= 0 {
		t.Fatalf("unexpected migration result: %+v", migRes)
	}

	// Re-resolve route: must now point to targetID and serve the migrated file!
	resolveReq2, _ := http.NewRequest(http.MethodPost, pHTTP.URL+"/v1/routes/resolve", nil)
	resolveReq2.Header.Set("Authorization", "Bearer cluster-business-token")
	resolveReq2.Header.Set("X-Runbox-Identity", "alice")
	resolveReq2.Header.Set("X-Runbox-Namespace", "acme")
	resp2, err := http.DefaultClient.Do(resolveReq2)
	if err != nil || resp2.StatusCode != http.StatusOK {
		t.Fatalf("re-resolve after migration failed: resp=%v err=%v", resp2, err)
	}
	var movedRoute sandbox.Route
	_ = json.NewDecoder(resp2.Body).Decode(&movedRoute)
	resp2.Body.Close()
	if movedRoute.NodeID != targetID {
		t.Fatalf("expected moved route on %s, got %s", targetID, movedRoute.NodeID)
	}

	getReq, _ := http.NewRequest(http.MethodGet, movedRoute.Endpoint+"/v1/path?path=project/hello.txt", nil)
	getReq.Header.Set("Authorization", "Bearer "+movedRoute.AccessToken)
	getResp, err := http.DefaultClient.Do(getReq)
	if err != nil || getResp.StatusCode != http.StatusOK {
		t.Fatalf("download from migrated target host failed: resp=%v err=%v", getResp, err)
	}
	gotBytes, _ := io.ReadAll(getResp.Body)
	getResp.Body.Close()
	if strings.TrimSpace(string(gotBytes)) != "migrated-payload" {
		t.Fatalf("unexpected migrated file content: %q", string(gotBytes))
	}

	// 4. Test stateless ephemeral route resolution!
	statelessBody, _ := json.Marshal(sandbox.ResolveRequest{Isolation: sandbox.IsolationEphemeral, Stateless: true})
	sReq, _ := http.NewRequest(http.MethodPost, pHTTP.URL+"/v1/routes/resolve", bytes.NewReader(statelessBody))
	sReq.Header.Set("Authorization", "Bearer cluster-business-token")
	sReq.Header.Set("X-Runbox-Identity", "alice")
	sReq.Header.Set("X-Runbox-Namespace", "acme")
	sReq.Header.Set("Content-Type", "application/json")
	sResp, err := http.DefaultClient.Do(sReq)
	if err != nil || sResp.StatusCode != http.StatusOK {
		t.Fatalf("stateless resolve failed: resp=%v err=%v", sResp, err)
	}
	var statelessRoute sandbox.Route
	_ = json.NewDecoder(sResp.Body).Decode(&statelessRoute)
	sResp.Body.Close()
	if !statelessRoute.Stateless || !statelessRoute.OneShot || statelessRoute.Isolation != sandbox.IsolationEphemeral {
		t.Fatalf("unexpected stateless route: %+v", statelessRoute)
	}
}

func TestStandaloneToPrimaryUpgradePreservesExistingWorkspaces(t *testing.T) {
	sharedRoot := t.TempDir()

	// Phase 1: Run in standalone mode and write data for "alice" (scoped to "acme").
	{
		sCfg := config.Defaults()
		sCfg.Role = config.Standalone
		sCfg.Root = sharedRoot
		sCfg.Token = "upgrade-business-token"
		sCfg.AllowMissingCapabilities = true

		sRunner, err := runner.Open(sCfg.Runner, sCfg.Persistence, nil)
		if err != nil {
			t.Fatal(err)
		}
		stateDir := filepath.Join(sCfg.Root, "state")
		sTokens, err := auth.Open(sRunner.State().DB(), auth.Bootstrap{
			BusinessToken: sCfg.Token,
			StateDir:      stateDir,
		})
		if err != nil {
			sRunner.Close()
			t.Fatal(err)
		}
		sMem := cache.Memory()
		sSrv := New(sCfg, sRunner, sTokens, sMem, nil)
		sHTTP := httptest.NewServer(sSrv.Handler())

		putReq, _ := http.NewRequest(http.MethodPut, sHTTP.URL+"/v1/path?path=legacy/report.txt", bytes.NewBufferString("from-standalone"))
		putReq.Header.Set("Authorization", "Bearer upgrade-business-token")
		putReq.Header.Set("X-Runbox-Identity", "alice")
		putReq.Header.Set("X-Runbox-Namespace", "acme")
		putReq.Header.Set("Content-Type", "application/octet-stream")
		putResp, err := http.DefaultClient.Do(putReq)
		if err != nil || putResp.StatusCode != http.StatusCreated {
			t.Fatalf("standalone upload failed: resp=%v err=%v", putResp, err)
		}
		putResp.Body.Close()

		sHTTP.Close()
		sMem.Close()
		sRunner.Close()
	}

	// Phase 2: Restart the exact same root volume as Role=Primary, enroll an empty Worker-2,
	// and verify Alice's cluster route resolves back to Primary (preserving her file!).
	pCfg := config.Defaults()
	pCfg.Role = config.Primary
	pCfg.Root = sharedRoot
	pCfg.Token = "upgrade-business-token"
	pCfg.AdminEnabled = true
	pCfg.AdminToken = "upgrade-admin-token"
	pCfg.AllowMissingCapabilities = true
	pCfg.AllowHTTPCluster = true
	pCfg.Schedulable = true

	pRunner, err := runner.Open(pCfg.Runner, pCfg.Persistence, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pRunner.Close()

	stateDir := filepath.Join(pCfg.Root, "state")
	pTokens, err := auth.Open(pRunner.State().DB(), auth.Bootstrap{
		BusinessToken: pCfg.Token,
		AdminEnabled:  true,
		AdminToken:    pCfg.AdminToken,
		StateDir:      stateDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	pMem := cache.Memory()
	defer pMem.Close()

	var pHandler http.Handler
	pHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pHandler.ServeHTTP(w, r)
	}))
	defer pHTTP.Close()

	pCfg.ControllerURL = pHTTP.URL
	pCfg.AdvertiseURL = pHTTP.URL

	pCtrl, err := node.OpenController(pRunner.State().DB(), pMem, pRunner.Settings(), pCfg.Cluster, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	pSrv := New(pCfg, pRunner, pTokens, pMem, nil)
	pSrv.BindController(pRunner.State(), pRunner.Settings(), pCtrl)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	localNode, err := pCtrl.EnableLocalNode(ctx, pCfg.AdvertiseURL, true, pRunner, nil, pSrv.Features(), pCfg.Root, pCfg.Version)
	if err != nil {
		t.Fatal(err)
	}
	pSrv.BindLocalNode(localNode)
	pHandler = pSrv.Handler()

	pAdminHTTP := httptest.NewServer(pSrv.AdminHandler())
	defer pAdminHTTP.Close()

	adm, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{BaseURL: pAdminHTTP.URL, Token: "upgrade-admin-token"})
	if err != nil {
		t.Fatal(err)
	}
	joinSecret, err := adm.RevealJoin(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// Enroll an empty Worker-2 (which has 0 assignments, so without adoption the scheduler would pick Worker-2!).
	wCfg := config.Defaults()
	wCfg.Role = config.Worker
	wCfg.Root = t.TempDir()
	wCfg.AllowMissingCapabilities = true
	wCfg.AllowHTTPCluster = true
	wCfg.ControllerURL = pHTTP.URL
	wCfg.JoinToken = joinSecret.Token

	wRunner, err := runner.Open(wCfg.Runner, wCfg.Persistence, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer wRunner.Close()
	wMem := cache.Memory()
	defer wMem.Close()
	wSrv := New(wCfg, wRunner, nil, wMem, nil)
	var wHandler http.Handler
	wHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wHandler.ServeHTTP(w, r)
	}))
	defer wHTTP.Close()
	wCfg.AdvertiseURL = wHTTP.URL

	worker, err := wSrv.RegisterWorker(ctx, wCfg)
	if err != nil {
		t.Fatal(err)
	}
	wHandler = wSrv.Handler()
	wCtx, wCancel := context.WithCancel(ctx)
	wDone := make(chan struct{})
	go func() {
		defer close(wDone)
		_ = worker.Run(wCtx, nil)
	}()
	defer func() {
		wCancel()
		<-wDone
	}()

	// Wait until Worker-2 is Ready too.
	for range 40 {
		nodes, _ := adm.ListNodes(ctx)
		readyCount := 0
		for _, n := range nodes {
			if n.Status == "ready" {
				readyCount++
			}
		}
		if readyCount == 2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Connect with SDK Cluster: true and read Alice's historical standalone file!
	clusterClient, err := sandbox.NewClient(sandbox.ClientOptions{
		Cluster:          true,
		AllowHTTPCluster: true,
		BaseURL:          pHTTP.URL,
		Token:            "upgrade-business-token",
		Identity:         sandbox.ScopedIdentity("acme", "alice"),
	})
	if err != nil {
		t.Fatal(err)
	}
	route, err := clusterClient.Resolve(ctx)
	if err != nil {
		t.Fatalf("Resolve historical alice failed: %v", err)
	}
	if route.NodeID != localNode.NodeID() {
		t.Fatalf("expected historical alice bound to primary %s, got %s", localNode.NodeID(), route.NodeID)
	}
	raw, err := clusterClient.ReadPath(ctx, sandbox.Identity{}, "legacy/report.txt")
	if err != nil || string(raw) != "from-standalone" {
		t.Fatalf("expected preserved standalone file 'from-standalone', got %q (err=%v)", string(raw), err)
	}
}
