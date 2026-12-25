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
	if !strings.HasPrefix(bi.Secret, "rb_bi_") {
		t.Fatalf("expected readable space token prefix rb_bi_, got %q", bi.Secret)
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
