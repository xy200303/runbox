package router_test

import (
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/cache"
	"github.com/xy200303/runbox/internal/daemon/infrastructure/database"
	authmodel "github.com/xy200303/runbox/internal/daemon/module/auth/model"
	authservice "github.com/xy200303/runbox/internal/daemon/module/auth/service"
	clustermodel "github.com/xy200303/runbox/internal/daemon/module/cluster/model"
	policymodel "github.com/xy200303/runbox/internal/daemon/module/policy/model"
	policyservice "github.com/xy200303/runbox/internal/daemon/module/policy/service"
	transferservice "github.com/xy200303/runbox/internal/daemon/module/transfer/service"
	"github.com/xy200303/runbox/internal/daemon/router"
	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/config"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type testStack struct {
	db         *database.Store
	authStore  *authmodel.Store
	identities *authservice.Registry
	tokens     *authservice.Service
	policy     *policyservice.Service
	host       *transferservice.Service
	clusterDB  *clustermodel.Store
	cache      cache.Cache
	server     *router.Server
}

func (st *testStack) Close() {
	if st.host != nil {
		_ = st.host.Close()
	}
	if st.policy != nil && st.policy.Admission() != nil {
		st.policy.Admission().Close()
	}
	if st.identities != nil {
		_ = st.identities.Close()
	}
	if st.cache != nil {
		_ = st.cache.Close()
	}
	if st.db != nil {
		_ = st.db.Close()
	}
}

func openTestStack(t *testing.T, cfg config.Config, withTokens bool) *testStack {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	dbStore, err := database.OpenBackend(cfg.Root, cfg.DBDriver, cfg.DBDSN)
	if err != nil {
		t.Fatalf("database: %v", err)
	}
	authStore, err := authmodel.New(dbStore)
	if err != nil {
		_ = dbStore.Close()
		t.Fatalf("auth store: %v", err)
	}
	identities, err := authservice.RestoreRegistry(authStore, false, cfg.UIDMin, cfg.UIDMax, logger)
	if err != nil {
		_ = dbStore.Close()
		t.Fatalf("identities: %v", err)
	}
	policyStore, err := policymodel.New(dbStore)
	if err != nil {
		_ = identities.Close()
		_ = dbStore.Close()
		t.Fatalf("policy store: %v", err)
	}
	policySvc, err := policyservice.Open(policyStore, admission.Limits(cfg.Runner.GatewayLimits()))
	if err != nil {
		_ = identities.Close()
		_ = dbStore.Close()
		t.Fatalf("policy service: %v", err)
	}
	mem := cache.Memory()

	var tokens *authservice.Service
	if withTokens {
		tokens, err = authservice.Open(authStore, authservice.Bootstrap{MasterToken: cfg.Token})
		if err != nil {
			_ = mem.Close()
			policySvc.Admission().Close()
			_ = identities.Close()
			_ = dbStore.Close()
			t.Fatalf("tokens: %v", err)
		}
	}

	hostSvc, err := transferservice.Open(transferservice.Options{
		Runner:     cfg.Runner,
		VolumeID:   dbStore.VolumeID(),
		PingState:  dbStore.Ping,
		Identities: identities,
		Admission:  policySvc.Admission(),
		Cache:      mem,
		Logger:     logger,
	})
	if err != nil {
		_ = mem.Close()
		policySvc.Admission().Close()
		_ = identities.Close()
		_ = dbStore.Close()
		t.Fatalf("host service: %v", err)
	}

	srv := router.New(router.Dependencies{
		Config:     cfg,
		Cache:      mem,
		Tokens:     tokens,
		Identities: identities,
		Policy:     policySvc,
		Host:       hostSvc,
		PingState:  dbStore.Ping,
		Logger:     logger,
	})
	return &testStack{
		db:         dbStore,
		authStore:  authStore,
		identities: identities,
		tokens:     tokens,
		policy:     policySvc,
		host:       hostSvc,
		clusterDB:  clustermodel.New(dbStore),
		cache:      mem,
		server:     srv,
	}
}

func testConfig(t *testing.T) config.Config {
	t.Helper()
	cfg := config.Defaults()
	cfg.Addr = ":0"
	cfg.Token = "test-key"
	root, err := os.MkdirTemp("", "runbox-server-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	cfg.Root = root
	cfg.MaxRequestBytes = 4 << 20
	cfg.MaxUploadBytes = 1 << 20
	cfg.UIDMax = 20100
	cfg.AllowMissingCapabilities = true
	cfg.Version = "test"
	return cfg
}

func newTestServer(t *testing.T, mutate func(*config.Config)) (*httptest.Server, *sandbox.Client, *testStack, config.Config) {
	t.Helper()
	cfg := testConfig(t)
	if mutate != nil {
		mutate(&cfg)
	}
	stack := openTestStack(t, cfg, !cfg.AllowAnonymous)
	t.Cleanup(stack.Close)

	ts := httptest.NewServer(stack.server.Handler())
	t.Cleanup(ts.Close)

	client, err := sandbox.NewClient(sandbox.ClientOptions{
		BaseURL:  ts.URL,
		Token:    cfg.Token,
		Identity: sandbox.NewIdentity("alice"),
	})
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	return ts, client, stack, cfg
}

func echoCommand(text string) string {
	if runtime.GOOS == "windows" {
		return "echo " + text
	}
	return "printf '%s\\n' " + shellQuote(text)
}

func writeCommand(relPath, content string) string {
	if runtime.GOOS == "windows" {
		return "echo " + content + "> " + filepath.FromSlash(relPath)
	}
	return "printf '%s' " + shellQuote(content) + " > " + relPath
}

func catCommand(relPath string) string {
	if runtime.GOOS == "windows" {
		return "type " + filepath.FromSlash(relPath)
	}
	return "cat " + shellQuote(relPath)
}

func exitCommand(code int) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("exit /b %d", code)
	}
	return fmt.Sprintf("exit %d", code)
}

func sleepCommand() string {
	if runtime.GOOS == "windows" {
		return "ping -n 6 127.0.0.1 >nul"
	}
	return "sleep 5"
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
