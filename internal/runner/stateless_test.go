package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/identity"
	"github.com/xy200303/runbox/internal/workspace"
	"github.com/xy200303/runbox/sdk/go"
)

func statelessOpts(t *testing.T) config.Runner {
	t.Helper()
	cfg := config.Defaults().Runner
	cfg.Root = t.TempDir()
	cfg.AllowMissingCapabilities = true
	return cfg
}

func TestStatelessMultiAndSingleTenant(t *testing.T) {
	opts := statelessOpts(t)
	r, err := OpenStateless(opts, StatelessConfig{TenantMode: TenantMulti}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	aliceKey, err := sandbox.ScopedIdentity("acme", "alice").CanonicalKey()
	if err != nil {
		t.Fatal(err)
	}
	bobKey, err := sandbox.ScopedIdentity("acme", "bob").CanonicalKey()
	if err != nil {
		t.Fatal(err)
	}

	// Simulate a file written directly by the host fast-file channel prior to container access.
	hostDir := filepath.Join(opts.Root, aliceKey)
	if _, err := workspace.EnsureRoot(hostDir, 0); err != nil {
		t.Fatal(err)
	}
	if err := workspace.InitDirs(hostDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hostDir, "hello.txt"), []byte("from-host\n"), 0600); err != nil {
		t.Fatal(err)
	}

	aliceCtx, err := identity.WithDelegated(context.Background(), aliceKey, "acme", 20001, 0)
	if err != nil {
		t.Fatal(err)
	}
	page, err := r.ReadText(aliceCtx, sandbox.Identity{Namespace: "acme"}, "hello.txt", workspace.TextRange{MaxBytes: 4096})
	if err != nil {
		t.Fatalf("ReadText host-created workspace: %v", err)
	}
	if strings.TrimSpace(page.Content) != "from-host" {
		t.Fatalf("unexpected content: %q", page.Content)
	}

	// Bob has no directory yet; read-only listing must 404 without creating one.
	bobCtx, err := identity.WithDelegated(context.Background(), bobKey, "acme", 20002, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.List(bobCtx, sandbox.Identity{Namespace: "acme"}, ""); err == nil {
		t.Fatal("expected 404 for uninitialized bob workspace")
	}

	// Evict detaches helpers without deleting host files.
	if err := r.EvictWorkspace(context.Background(), aliceKey, 20001, false); err != nil {
		t.Fatalf("EvictWorkspace: %v", err)
	}
	if _, err := os.Stat(filepath.Join(hostDir, "hello.txt")); err != nil {
		t.Fatalf("EvictWorkspace must preserve host workspace files: %v", err)
	}

	// Single-tenant runner binds to the first subject (warm pool behavior) and rejects foreign subjects.
	singleOpts := statelessOpts(t)
	single, err := OpenStateless(singleOpts, StatelessConfig{TenantMode: TenantSingle}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer single.Close()

	if _, err := single.ChangeText(aliceCtx, sandbox.Identity{Namespace: "acme"}, "note.txt", workspace.TextChange{Content: []byte("bound")}); err != nil {
		t.Fatalf("single ChangeText: %v", err)
	}
	if _, err := os.Stat(filepath.Join(singleOpts.Root, "note.txt")); err != nil {
		t.Fatalf("expected single-tenant file directly at /workspace root: %v", err)
	}
	if _, err := single.ChangeText(bobCtx, sandbox.Identity{Namespace: "acme"}, "evil.txt", workspace.TextChange{Content: []byte("no")}); err == nil {
		t.Fatal("single-tenant container must reject a second distinct identity")
	}
	snap := single.ActivitySnapshot()
	if snap.TenantMode != TenantSingle || snap.BoundSubject != aliceKey || snap.ActiveOps != 0 {
		t.Fatalf("unexpected activity snapshot: %+v", snap)
	}
}
