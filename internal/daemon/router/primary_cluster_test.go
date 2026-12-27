package router_test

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

	clusterservice "github.com/xy200303/runbox/internal/daemon/module/cluster/service"
	"github.com/xy200303/runbox/internal/shared/config"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func TestSQLiteZeroDepClusterAndP2PWorkspaceMigration(t *testing.T) {
	pCfg := config.Defaults()
	pCfg.Role = config.ServerRole
	pCfg.Root = t.TempDir()
	pCfg.Token = "cluster-master-token"
	pCfg.AdminEnabled = true
	pCfg.AllowMissingCapabilities = true
	pCfg.AllowHTTPCluster = true
	pCfg.Schedulable = true

	pStack := openTestStack(t, pCfg, true)
	defer pStack.Close()

	var pHandler http.Handler
	pHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pHandler.ServeHTTP(w, r)
	}))
	defer pHTTP.Close()

	pCfg.ControllerURL = pHTTP.URL
	pCfg.AdvertiseURL = pHTTP.URL
	pStack.server.SetAdvertiseURL(pHTTP.URL)

	stateDir := filepath.Join(pCfg.Root, "state")
	pCtrl, err := clusterservice.OpenController(pStack.clusterDB, pStack.tokens, pStack.cache, pStack.policy, pCfg.Cluster, stateDir)
	if err != nil {
		t.Fatalf("OpenController on SQLite: %v", err)
	}
	pStack.server.BindController(pCtrl)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	localNode, err := pCtrl.EnableLocalNode(
		ctx,
		pCfg.AdvertiseURL,
		true,
		pStack.host,
		pStack.identities,
		nil,
		pStack.server.Features(),
		pCfg.Root,
		pCfg.Version,
	)
	if err != nil {
		t.Fatalf("EnableLocalNode: %v", err)
	}
	pStack.server.BindLocalNode(localNode)
	pHandler = pStack.server.Handler()

	localDone := make(chan struct{})
	go func() {
		defer close(localDone)
		localNode.Run(ctx, nil)
	}()
	defer func() {
		cancel()
		<-localDone
	}()

	adm, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{
		BaseURL: pHTTP.URL,
		Token:   "cluster-master-token",
	})
	if err != nil {
		t.Fatal(err)
	}

	joinSecret, err := adm.RevealJoin(ctx)
	if err != nil {
		t.Fatalf("RevealJoin: %v", err)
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
		t.Fatalf("OpenWorker against SQLite Primary: %v", err)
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

	resolveReq, _ := http.NewRequest(http.MethodPost, pHTTP.URL+"/v1/routes/resolve", nil)
	resolveReq.Header.Set("Authorization", "Bearer cluster-master-token")
	resolveReq.Header.Set("X-Runbox-Identity", "alice")
	resolveReq.Header.Set("X-Runbox-Namespace", "acme")
	resp, err := http.DefaultClient.Do(resolveReq)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("resolve failed: resp=%v err=%v", resp, err)
	}
	var initialRoute sandbox.Route
	_ = json.NewDecoder(resp.Body).Decode(&initialRoute)
	resp.Body.Close()

	putReq, _ := http.NewRequest(http.MethodPut, initialRoute.Endpoint+"/v1/path?path=project/hello.txt", bytes.NewBufferString("migrated-payload\n"))
	putReq.Header.Set("Authorization", "Bearer "+initialRoute.AccessToken)
	putReq.Header.Set("Content-Type", "application/octet-stream")
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil || putResp.StatusCode != http.StatusCreated {
		t.Fatalf("upload to assigned node failed: resp=%v err=%v", putResp, err)
	}
	putResp.Body.Close()

	targetID := localNode.NodeID()
	if initialRoute.NodeID == localNode.NodeID() {
		targetID = workerID
	}
	aliceKey, _ := sandbox.ScopedIdentity("acme", "alice").CanonicalKey()
	migRes, err := adm.MigrateWorkspaces(ctx, initialRoute.NodeID, sandbox.WorkspaceMigration{
		TargetNodeID: targetID,
		IdentityHash: aliceKey,
	})
	if err != nil || migRes.Moved != 1 || migRes.TargetNodeID != targetID || migRes.Bytes <= 0 {
		t.Fatalf("unexpected migration result: %+v err=%v", migRes, err)
	}

	resolveReq2, _ := http.NewRequest(http.MethodPost, pHTTP.URL+"/v1/routes/resolve", nil)
	resolveReq2.Header.Set("Authorization", "Bearer cluster-master-token")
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

	statelessBody, _ := json.Marshal(sandbox.ResolveRequest{Isolation: sandbox.IsolationEphemeral, Stateless: true})
	sReq, _ := http.NewRequest(http.MethodPost, pHTTP.URL+"/v1/routes/resolve", bytes.NewReader(statelessBody))
	sReq.Header.Set("Authorization", "Bearer cluster-master-token")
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

	{
		sCfg := config.Defaults()
		sCfg.Role = config.Standalone
		sCfg.Root = sharedRoot
		sCfg.Token = "upgrade-business-token"
		sCfg.AllowMissingCapabilities = true

		sStack := openTestStack(t, sCfg, true)
		sHTTP := httptest.NewServer(sStack.server.Handler())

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
		sStack.Close()
	}

	pCfg := config.Defaults()
	pCfg.Role = config.ServerRole
	pCfg.Root = sharedRoot
	pCfg.Token = "upgrade-business-token"
	pCfg.AdminEnabled = true
	pCfg.AllowMissingCapabilities = true
	pCfg.AllowHTTPCluster = true
	pCfg.Schedulable = true

	pStack := openTestStack(t, pCfg, true)
	defer pStack.Close()

	var pHandler http.Handler
	pHTTP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pHandler.ServeHTTP(w, r)
	}))
	defer pHTTP.Close()

	pCfg.ControllerURL = pHTTP.URL
	pCfg.AdvertiseURL = pHTTP.URL
	pStack.server.SetAdvertiseURL(pHTTP.URL)

	stateDir := filepath.Join(pCfg.Root, "state")
	pCtrl, err := clusterservice.OpenController(pStack.clusterDB, pStack.tokens, pStack.cache, pStack.policy, pCfg.Cluster, stateDir)
	if err != nil {
		t.Fatal(err)
	}
	pStack.server.BindController(pCtrl)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	localNode, err := pCtrl.EnableLocalNode(
		ctx,
		pCfg.AdvertiseURL,
		true,
		pStack.host,
		pStack.identities,
		nil,
		pStack.server.Features(),
		pCfg.Root,
		pCfg.Version,
	)
	if err != nil {
		t.Fatal(err)
	}
	pStack.server.BindLocalNode(localNode)
	pHandler = pStack.server.Handler()

	adm, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{BaseURL: pHTTP.URL, Token: "upgrade-business-token"})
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

	worker, err := clusterservice.OpenWorker(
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
	wStack.server.BindWorker(worker)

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
	key, _ := sandbox.ScopedIdentity("acme", "alice").CanonicalKey()
	file, err := adm.DownloadWorkspaceFile(ctx, key, "legacy/report.txt")
	if err != nil {
		t.Fatalf("Admin failed to open a primary-local workspace: %v", err)
	}
	data, err := io.ReadAll(file)
	file.Close()
	if err != nil || string(data) != "from-standalone" {
		t.Fatalf("Admin returned wrong content from the local node: %v", err)
	}
	raw, err := clusterClient.ReadPath(ctx, sandbox.Identity{}, "legacy/report.txt")
	if err != nil || string(raw) != "from-standalone" {
		t.Fatalf("expected preserved standalone file 'from-standalone', got %q (err=%v)", string(raw), err)
	}
}
