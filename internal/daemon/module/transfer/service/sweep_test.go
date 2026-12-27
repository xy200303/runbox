package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/cache"
	"github.com/xy200303/runbox/internal/daemon/infrastructure/database"
	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	authmodel "github.com/xy200303/runbox/internal/daemon/module/auth/model"
	authservice "github.com/xy200303/runbox/internal/daemon/module/auth/service"
	transferservice "github.com/xy200303/runbox/internal/daemon/module/transfer/service"
	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/config"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func openHostFixture(t *testing.T, mutate func(*config.Runner)) (*transferservice.Service, *authmodel.Store, *admission.Admission, string) {
	t.Helper()
	root := testVolumeRoot(t)
	cfg := config.Defaults().Runner
	cfg.Root = root
	cfg.UIDMax = 20050
	cfg.AllowMissingCapabilities = true
	if mutate != nil {
		mutate(&cfg)
	}

	return openHostAt(t, cfg)
}

func openHostAt(t *testing.T, cfg config.Runner) (*transferservice.Service, *authmodel.Store, *admission.Admission, string) {
	t.Helper()
	root := cfg.Root
	dbStore, err := database.OpenVolume(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dbStore.Close() })

	authStore, err := authmodel.New(dbStore)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	identities, err := authservice.RestoreRegistry(authStore, false, cfg.UIDMin, cfg.UIDMax, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = identities.Close() })

	adm := admission.New(admission.Limits(cfg.GatewayLimits()))
	t.Cleanup(adm.Close)

	mem := cache.Memory()
	t.Cleanup(func() { _ = mem.Close() })

	host, err := transferservice.Open(transferservice.Options{
		Runner:     cfg,
		VolumeID:   dbStore.VolumeID(),
		PingState:  dbStore.Ping,
		Identities: identities,
		Admission:  adm,
		Cache:      mem,
		Logger:     logger,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = host.Close() })
	return host, authStore, adm, root
}

func TestSweepAndPreviewCleanup(t *testing.T) {
	host, _, adm, root := openHostFixture(t, func(r *config.Runner) {
		r.Retention = 50 * time.Millisecond
	})
	ctx := context.Background()
	alice := sandbox.NewIdentity("alice")
	if _, err := host.WritePath(ctx, alice, "old.txt", strings.NewReader("old"), 3); err != nil {
		t.Fatalf("write: %v", err)
	}
	key, _ := alice.CanonicalKey()
	wsDir := filepath.Join(root, "workspaces", key)
	if err := os.WriteFile(filepath.Join(wsDir, "out", "deliver.txt"), []byte("payload"), 0o600); err != nil {
		t.Fatalf("write out: %v", err)
	}
	_ = adm.Configure(admission.Limits{RetentionSeconds: 3600})
	if swept, err := host.Sweep(ctx); err != nil || swept != 0 {
		t.Fatalf("active workspace swept early: %d %v", swept, err)
	}
	time.Sleep(1100 * time.Millisecond)
	if prev := host.PreviewCleanup(1); prev.Eligible != 1 {
		t.Fatalf("expected 1 eligible workspace in PreviewCleanup, got %+v", prev)
	}
	_ = adm.Configure(admission.Limits{RetentionSeconds: 1})
	swept, err := host.Sweep(ctx)
	if err != nil || swept != 1 {
		t.Fatalf("sweep: %d, %v", swept, err)
	}
	if _, err := os.Stat(wsDir); !os.IsNotExist(err) {
		t.Fatal("expired workspace still exists")
	}
}

func TestDeleteWorkspaceReleasesUID(t *testing.T) {
	host, authStore, _, _ := openHostFixture(t, func(r *config.Runner) {
		r.UIDMin = 20000
		r.UIDMax = 20002
	})
	ctx := context.Background()
	first := sandbox.NewIdentity("recycle-a")
	second := sandbox.NewIdentity("recycle-b")
	third := sandbox.NewIdentity("recycle-c")

	for _, id := range []sandbox.Identity{first, second} {
		if _, err := host.WritePath(ctx, id, "a.txt", strings.NewReader("ok"), 2); err != nil {
			t.Fatalf("warm %v: %v", id, err)
		}
	}
	if _, err := host.WritePath(ctx, third, "a.txt", strings.NewReader("ok"), 2); err == nil {
		t.Fatal("third identity should exhaust the UID pool")
	}

	key, _ := first.CanonicalKey()
	if err := host.DeleteWorkspace(ctx, first); err != nil {
		t.Fatalf("delete workspace: %v", err)
	}
	if _, err := authStore.GetIdentity(ctx, key); !errors.Is(err, authcontract.ErrIdentityNotFound) {
		t.Fatalf("identity row must be removed so UID can be reused, got %v", err)
	}
	if _, err := host.WritePath(ctx, third, "a.txt", strings.NewReader("ok"), 2); err != nil {
		t.Fatalf("freed UID should be reusable: %v", err)
	}
}

// The Linux helper drops privileges. It must be able to traverse the
// parent of the volume, unlike the private parent created by t.TempDir.
func testVolumeRoot(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp("", "runbox-host-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })

	return root
}
