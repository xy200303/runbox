package model_test

import (
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/database"
	"github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	authmodel "github.com/xy200303/runbox/internal/daemon/module/auth/model"
	authservice "github.com/xy200303/runbox/internal/daemon/module/auth/service"
	"github.com/xy200303/runbox/internal/shared/caller"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func tokenFixture(t *testing.T) (*database.Store, *authservice.Service, contract.Token, contract.Credential) {
	t.Helper()
	state := t.TempDir()
	dbStore, err := database.Open(filepath.Join(state, "runbox.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dbStore.Close() })

	st, err := authmodel.New(dbStore)
	if err != nil {
		t.Fatal(err)
	}
	s, err := authservice.Open(st, authservice.Bootstrap{MasterToken: "test-master"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := s.Authenticate("test-master", contract.Admin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate("test-master", contract.Business); err != nil {
		t.Fatalf("master token must authenticate business plane: %v", err)
	}
	bi, err := s.Create(t.Context(), root, "init-bi", contract.Grant{
		SpaceSpec: sandbox.SpaceSpec{
			Name:         "bi",
			WorkspaceDir: "/data/bi",
			Isolated:     true,
			Image:        "full",
			CPUs:         4,
			MemoryMB:     4096,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return dbStore, s, root, bi
}

func TestSpaceTokenIsolationAndInPlaceUpdate(t *testing.T) {
	_, s, root, bi := tokenFixture(t)
	pubID, ok := contract.ParseStructuredToken(bi.Secret)
	if !ok || bi.ID != "tok_"+pubID || bi.TokenPreview != "rb_"+pubID {
		t.Fatalf("expected structured token rb_<8hex>_<secret>, got secret=%q id=%q preview=%q", bi.Secret, bi.ID, bi.TokenPreview)
	}
	tok, err := s.Authenticate(bi.Secret, contract.Business)
	if err != nil || tok.Name != "bi" || !tok.Isolated || tok.MemoryMB != 4096 {
		t.Fatalf("unexpected space token: %+v err=%v", tok, err)
	}
	if _, err := s.Authenticate(bi.Secret, contract.Admin); err == nil {
		t.Fatal("space token must not access Admin plane")
	}
	if _, err := s.Create(t.Context(), root, "dup", contract.Grant{SpaceSpec: sandbox.SpaceSpec{Name: "bi"}}); err == nil {
		t.Fatal("expected duplicate active space name to fail")
	}
	newMem := int64(8192)
	newTTL := 1800
	updated, err := s.UpdateSpace(t.Context(), root, "upd", "bi", sandbox.SpacePatch{
		MemoryMB:       &newMem,
		IdleTTLSeconds: &newTTL,
	})
	if err != nil || updated.MemoryMB != 8192 || updated.IdleTTLSeconds != 1800 {
		t.Fatalf("UpdateSpace failed: %+v err=%v", updated, err)
	}
	tokAfter, err := s.Authenticate(bi.Secret, contract.Business)
	if err != nil || tokAfter.MemoryMB != 8192 {
		t.Fatalf("expected existing secret to reflect updated space memory: %+v err=%v", tokAfter, err)
	}
	if err := s.Revoke(t.Context(), root, "rev-master", root.ID); err == nil {
		t.Fatal("expected revoking master token to be rejected")
	}
	if err := s.Revoke(t.Context(), root, "rev-bi", "bi"); err != nil {
		t.Fatalf("Revoke by space name failed: %v", err)
	}
	if _, err := s.Authenticate(bi.Secret, contract.Business); err == nil {
		t.Fatal("revoked space token still accepted")
	}
	if _, err := s.Create(t.Context(), root, "recreate-bi", contract.Grant{SpaceSpec: sandbox.SpaceSpec{Name: "bi"}}); err != nil {
		t.Fatalf("recreating revoked space failed: %v", err)
	}
}

func TestScopedGrants(t *testing.T) {
	_, s, root, _ := tokenFixture(t)
	past := time.Now().Add(-time.Minute)
	for _, g := range []contract.Grant{
		{Purpose: contract.Admin, Permissions: []string{contract.Read}},
		{Purpose: contract.Business, Permissions: []string{contract.Read}, Namespaces: []string{".."}},
		{Purpose: contract.Business, Permissions: []string{contract.Metrics}, Namespaces: []string{"A"}},
		{Purpose: contract.Admin, Permissions: []string{contract.JoinReveal}, Namespaces: []string{"A"}},
		{Purpose: contract.Business, Permissions: []string{contract.Read}, ExpiresAt: &past},
		{SpaceSpec: sandbox.SpaceSpec{Name: "default"}},
		{SpaceSpec: sandbox.SpaceSpec{Name: "admin"}},
	} {
		if _, err := s.Create(t.Context(), root, "bad", g); err == nil {
			t.Fatalf("accepted invalid grant: %+v", g)
		}
	}
}

func TestConcurrentRotation(t *testing.T) {
	_, s, root, bi := tokenFixture(t)
	var wg sync.WaitGroup
	successes := make(chan string, 12)
	for range cap(successes) {
		wg.Go(func() {
			next, err := s.Rotate(t.Context(), root, "rotate", bi.ID)
			if err == nil {
				successes <- next.Secret
			}
		})
	}
	wg.Wait()
	if len(successes) != 1 {
		t.Fatalf("%d rotations succeeded", len(successes))
	}
	if _, err := s.Authenticate(bi.Secret, contract.Business); err == nil {
		t.Fatal("old credential still valid")
	}
	newSecret := <-successes
	rotated, err := s.Authenticate(newSecret, contract.Business)
	if err != nil || rotated.Name != "bi" || rotated.WorkspaceDir != filepath.Clean("/data/bi") {
		t.Fatalf("rotated space token lost SpaceSpec: %+v err=%v", rotated, err)
	}
}

func TestRollbackWhenAuditFails(t *testing.T) {
	dbStore, s, root, bi := tokenFixture(t)
	if err := dbStore.DB().Migrator().DropTable(&database.AuditRow{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateGroup(t.Context(), root, "group-create", sandbox.GroupSpec{Name: "rollback"}); err == nil {
		t.Fatal("group create should fail with its audit")
	}
	var count int64
	if err := dbStore.DB().Table("groups").Where("name = ?", "rollback").Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("group survived rollback: %d %v", count, err)
	}
	if _, err := s.Rotate(t.Context(), root, "rotate", bi.ID); err == nil {
		t.Fatal("expected audit failure")
	}
	if _, err := s.Authenticate(bi.Secret, contract.Business); err != nil {
		t.Fatal(err)
	}
}

func TestUIDLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runbox.db")
	open := func() (*authmodel.Store, *authservice.Registry) {
		dbStore, err := database.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		st, err := authmodel.New(dbStore)
		if err != nil {
			t.Fatal(err)
		}
		reg, err := authservice.RestoreRegistry(st, true, 20000, 20001, slog.Default())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = reg.Close() })
		return st, reg
	}
	alice, err := caller.Resolve(sandbox.ScopedIdentity("team", "alice"))
	if err != nil {
		t.Fatal(err)
	}
	bob, err := caller.Resolve(sandbox.NewIdentity("bob"))
	if err != nil {
		t.Fatal(err)
	}
	_, r := open()
	uid, err := r.Assign(alice)
	if err != nil || uid != 20000 {
		t.Fatalf("first uid = %d, %v", uid, err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	st, r := open()
	if got, err := r.Assign(alice); err != nil || got != uid {
		t.Fatalf("after restart = %d, %v", got, err)
	}
	if err := r.Release(alice.Key(), func(int) error { return errors.New("still running") }); err == nil {
		t.Fatal("reap failure was not reported")
	}
	if _, err := r.Assign(bob); err == nil {
		t.Fatal("a UID with live processes was reused")
	}
	if err := r.Release(alice.Key(), func(got int) error {
		if got != uid {
			t.Fatalf("reaped uid %d, want %d", got, uid)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetIdentity(t.Context(), alice.Key()); !errors.Is(err, contract.ErrIdentityNotFound) {
		t.Fatalf("stale record: %v", err)
	}
	if got, err := r.Assign(bob); err != nil || got != uid {
		t.Fatalf("recycled uid = %d, %v", got, err)
	}
}

func TestStructuredTokenBitmaskGlobAndReadOnlyBootstrap(t *testing.T) {
	state := t.TempDir()
	dbStore, err := database.Open(filepath.Join(state, "runbox.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dbStore.Close() })

	st, err := authmodel.New(dbStore)
	if err != nil {
		t.Fatal(err)
	}
	s, err := authservice.Open(st, authservice.Bootstrap{
		MasterToken:   "master-root-2026",
		ReadOnlyToken: "readonly-env-2026",
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()

	root, err := s.Authenticate("master-root-2026", contract.Admin)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Optional RUNBOX_READONLY_TOKEN works across both Business & Admin planes in read-only mode.
	roBiz, err := s.Authenticate("readonly-env-2026", contract.Business)
	if err != nil {
		t.Fatalf("ReadOnlyToken business auth failed: %v", err)
	}
	roAdm, err := s.Authenticate("readonly-env-2026", contract.Admin)
	if err != nil || roAdm.ID != roBiz.ID {
		t.Fatalf("ReadOnlyToken admin auth failed: %+v err=%v", roAdm, err)
	}
	if !s.EnforceCap(roAdm.ID, "default", contract.CapFilesRead) ||
		!s.EnforceCap(roAdm.ID, "default", contract.CapAdminAccess) ||
		!s.EnforceCap(roAdm.ID, contract.DomainSystem, contract.CapSystemMetricsRead) {
		t.Fatal("ReadOnlyToken missing expected read/metrics capabilities")
	}
	for _, denied := range []contract.CapMask{
		contract.CapSandboxExec,
		contract.CapFilesWrite,
		contract.CapWorkspacesDelete,
		contract.CapTokensWrite,
		contract.CapPoliciesWrite,
	} {
		if s.EnforceCap(roAdm.ID, "default", denied) {
			t.Fatalf("ReadOnlyToken unexpectedly granted capability %d", denied)
		}
	}
	if s.EnforceCap(roAdm.ID, contract.DomainSystem, contract.CapSystemGroupsManage) {
		t.Fatal("ReadOnlyToken unexpectedly granted CapSystemGroupsManage")
	}

	// 2. Create groups crm-prod, crm-dev, uni-agent and test precompiled glob matching + ':' boundary safety.
	for _, gName := range []string{"crm-prod", "crm-dev", "uni-agent"} {
		if _, err := s.CreateGroup(ctx, root, "grp-"+gName, sandbox.GroupSpec{Name: gName}); err != nil {
			t.Fatalf("CreateGroup %s failed: %v", gName, err)
		}
	}
	globTok, err := s.Create(ctx, root, "glob-tok", contract.Grant{
		Label:      "crm-wildcard",
		Role:       sandbox.RoleGroupRunner,
		Groups:     []string{"crm-*"},
		Namespaces: []string{"tenant_a:*"},
	})
	if err != nil {
		t.Fatalf("Create glob token failed: %v", err)
	}
	pubID, ok := contract.ParseStructuredToken(globTok.Secret)
	if !ok {
		t.Fatalf("expected structured rb_<8hex>_<secret>, got %q", globTok.Secret)
	}
	if _, err := s.Authenticate("rb_"+pubID+"_tamperedsecret0000", contract.Business); err == nil {
		t.Fatal("tampered secret accepted")
	}
	if _, err := s.Authenticate("rb_deadbeef_"+strings.TrimPrefix(globTok.Secret, "rb_"+pubID+"_"), contract.Business); err == nil {
		t.Fatal("unknown 8-hex public ID accepted")
	}

	authGlob, err := s.Authenticate(globTok.Secret, contract.Business)
	if err != nil {
		t.Fatal(err)
	}
	if !s.EnforceCap(authGlob.ID, "crm-prod", contract.CapSandboxExec) || !s.EnforceCap(authGlob.ID, "crm-dev", contract.CapSandboxExec) {
		t.Fatal("crm-* glob token failed to match crm-prod or crm-dev")
	}
	if s.EnforceCap(authGlob.ID, "uni-agent", contract.CapSandboxExec) || s.EnforceCap(authGlob.ID, "default", contract.CapSandboxExec) {
		t.Fatal("crm-* glob token matched non-crm group")
	}
	if !authGlob.Allows("tenant_a:proj1") || authGlob.Allows("tenant_ab:proj1") || authGlob.Allows("tenant_b:proj1") {
		t.Fatal("tenant_a:* glob pattern failed ':' separator boundary check")
	}

	// 3. Zero-downtime RotateWithGrace keeps old credential active until revoked or expired.
	rotated, err := s.RotateWithGrace(ctx, root, "rot-grace", globTok.ID, 120)
	if err != nil {
		t.Fatalf("RotateWithGrace failed: %v", err)
	}
	if _, err := s.Authenticate(globTok.Secret, contract.Business); err != nil {
		t.Fatalf("expected grace-period predecessor token to stay active: %v", err)
	}
	if _, err := s.Authenticate(rotated.Secret, contract.Business); err != nil {
		t.Fatalf("expected rotated successor token to authenticate: %v", err)
	}
	if err := s.Revoke(ctx, root, "end-grace", globTok.ID); err != nil {
		t.Fatalf("Revoke grace predecessor failed: %v", err)
	}
	if _, err := s.Authenticate(globTok.Secret, contract.Business); err == nil {
		t.Fatal("revoked grace predecessor still accepted")
	}
	if _, err := s.Authenticate(rotated.Secret, contract.Business); err != nil {
		t.Fatalf("successor token broken by predecessor revoke: %v", err)
	}
}
