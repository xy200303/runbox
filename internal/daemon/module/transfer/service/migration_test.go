package service_test

import (
	"bytes"
	"context"
	contract "github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	"github.com/xy200303/runbox/internal/shared/config"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func TestMigrationAbortStageAndRetry(t *testing.T) {
	src, _, _, root := openHostFixture(t, nil)
	dst, _, _, dest := openHostFixture(t, nil)
	ctx := context.Background()
	id := sandbox.NewIdentity("alice")
	key, _ := id.CanonicalKey()
	x := contract.Migration{Subject: key, ID: "move-1"}
	put := func() {
		t.Helper()
		if _, err := src.WritePath(ctx, id, "file", strings.NewReader("safe"), 4); err != nil {
			t.Fatal(err)
		}
	}
	put()
	if _, err := src.ExportWorkspaceTar(ctx, x, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := src.WritePath(ctx, id, "file", strings.NewReader("busy"), 4); err == nil {
		t.Fatal("copy must be fenced")
	}
	for range 2 {
		if err := src.FinishMigration(ctx, x, "abort"); err != nil {
			t.Fatal(err)
		}
	}
	put()
	var buf bytes.Buffer
	x.ID = "move-2"
	if _, err := src.ExportWorkspaceTar(ctx, x, &buf, nil); err != nil {
		t.Fatal(err)
	}
	stale := x
	stale.ID = "move-1"
	if err := src.FinishMigration(ctx, stale, "retire"); err == nil {
		t.Fatal("stale retirement")
	}
	live := filepath.Join(dest, "workspaces", key)
	if _, err := dst.ImportWorkspaceTar(ctx, x, bytes.NewReader(buf.Bytes()[:buf.Len()-4])); err == nil {
		t.Fatal("accepted truncated checksum")
	}
	if _, err := dst.ImportWorkspaceTar(ctx, x, bytes.NewReader(buf.Bytes())); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(live); !os.IsNotExist(err) {
		t.Fatal("premature publication")
	}
	if err := dst.FinishMigration(ctx, x, "abort"); err != nil {
		t.Fatal(err)
	}
	if _, err := dst.ImportWorkspaceTar(ctx, x, &buf); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := dst.FinishMigration(ctx, x, "activate"); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{live, filepath.Join(root, "workspaces", key)} {
		if b, err := os.ReadFile(filepath.Join(dir, "file")); err != nil || string(b) != "safe" {
			t.Fatalf("lost file: %q %v", b, err)
		}
	}
	for range 2 {
		if err := src.FinishMigration(ctx, x, "retire"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "workspaces", key)); !os.IsNotExist(err) {
		t.Fatal("source not removed")
	}
	if _, err := dst.ImportWorkspaceTar(ctx, x, &buf); err == nil {
		t.Fatal("replaced existing workspace")
	}
}

func TestMigrationRestartRetainsFences(t *testing.T) {
	root, dest := testVolumeRoot(t), testVolumeRoot(t)
	srcCfg := config.Defaults().Runner
	srcCfg.UIDMax = 20050
	srcCfg.AllowMissingCapabilities = true
	srcCfg.Root = root
	dstCfg := srcCfg
	dstCfg.Root = dest
	ctx := t.Context()
	id := sandbox.GroupScopedIdentity("billing", "customer", "alice")
	key, _ := id.CanonicalKey()
	x := contract.Migration{ID: "resume", Subject: key, Group: "billing", Namespace: "customer"}
	if !t.Run("stage", func(t *testing.T) {
		src, _, _, _ := openHostAt(t, srcCfg)
		dst, _, _, _ := openHostAt(t, dstCfg)
		if _, err := src.WritePath(ctx, id, "ledger", strings.NewReader("data"), 4); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		if _, err := src.ExportWorkspaceTar(ctx, x, &buf, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := dst.ImportWorkspaceTar(ctx, x, &buf); err != nil {
			t.Fatal(err)
		}
	}) {
		return
	}
	src, _, _, _ := openHostAt(t, srcCfg)
	dst, _, _, _ := openHostAt(t, dstCfg)
	if _, err := src.WritePath(ctx, id, "ledger", strings.NewReader("bad"), 3); err == nil {
		t.Fatal("source wrote during handoff")
	}
	if _, err := dst.WritePath(ctx, id, "ledger", strings.NewReader("bad"), 3); err == nil {
		t.Fatal("target wrote before activation")
	}
	if err := dst.FinishMigration(ctx, x, "activate"); err != nil {
		t.Fatal(err)
	}
	if err := src.FinishMigration(ctx, x, "retire"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "workspaces", key)); !os.IsNotExist(err) {
		t.Fatal("source still present")
	}
	if data, err := os.ReadFile(filepath.Join(dest, "workspaces", key, "ledger")); err != nil || string(data) != "data" {
		t.Fatalf("bad recovery %q %v", data, err)
	}
}

func TestMigrationCancellationReleasesActivity(t *testing.T) {
	host, _, _, _ := openHostFixture(t, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	id := sandbox.NewIdentity("cancel")
	key, _ := id.CanonicalKey()
	x := contract.Migration{ID: "cancel", Subject: key}
	if _, err := host.WritePath(ctx, id, "item", strings.NewReader("ok"), 2); err != nil {
		t.Fatal(err)
	}
	if _, err := host.ExportWorkspaceTar(ctx, x, io.Discard, func() error { cancel(); return nil }); err == nil {
		t.Fatal("cancelled export succeeded")
	}
	if _, err := host.WritePath(t.Context(), id, "item", strings.NewReader("ok"), 2); err != nil {
		t.Fatal(err)
	}
}

func TestNoSilentLossOnUnsupportedEntry(t *testing.T) {
	host, _, _, base := openHostFixture(t, nil)
	ctx := t.Context()
	id := sandbox.NewIdentity("link-owner")
	key, _ := id.CanonicalKey()
	x := contract.Migration{ID: "unsupported", Subject: key}
	if _, err := host.WritePath(ctx, id, "source", strings.NewReader("ok"), 2); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "workspaces", key, "link")
	if err := os.Symlink("source", alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := host.ExportWorkspaceTar(ctx, x, io.Discard, nil); err == nil {
		t.Fatal("partial export accepted")
	}
	if _, err := host.WritePath(ctx, id, "source", strings.NewReader("ok"), 2); err != nil {
		t.Fatal(err)
	}
}
