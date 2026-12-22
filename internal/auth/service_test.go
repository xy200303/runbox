package auth

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/audit"
	"github.com/xy200303/runbox/internal/store"
)

func fixture(t *testing.T) (*Service, Token) {
	t.Helper()
	state := t.TempDir()
	st, err := store.Open(filepath.Join(state, "runbox.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s, err := Open(st.DB(), Bootstrap{StateDir: state, AdminEnabled: true, BusinessToken: "test-data", AdminToken: "test-admin"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := s.Authenticate("test-admin", Admin)
	if err != nil {
		t.Fatal(err)
	}
	return s, root
}

func TestScopedGrants(t *testing.T) {
	s, root := fixture(t)
	past := time.Now().Add(-time.Minute)
	for _, g := range []Grant{
		{Purpose: Admin, Permissions: []string{Read}},
		{Purpose: Business, Permissions: []string{Read}, Namespaces: []string{".."}},
		{Purpose: Business, Permissions: []string{Metrics}, Namespaces: []string{"A"}},
		{Purpose: Admin, Permissions: []string{JoinReveal}, Namespaces: []string{"A"}},
		{Purpose: Business, Permissions: []string{Read}, ExpiresAt: &past},
	} {
		if _, err := s.Create(t.Context(), root, "bad", g); err == nil {
			t.Fatalf("accepted invalid grant: %+v", g)
		}
	}
	scoped, err := s.Create(t.Context(), root, "manager", Grant{Purpose: Admin, Permissions: []string{TokensRead, TokensWrite, AuditRead}, Namespaces: []string{"A"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, ns := range [][]string{nil, {"B"}, {"A", "B"}} {
		if _, err := s.Create(t.Context(), scoped.Token, "bad", Grant{Purpose: Business, Permissions: []string{Read}, Namespaces: ns}); err == nil {
			t.Fatal("issued broader grant")
		}
	}
	if err := s.Revoke(t.Context(), scoped.Token, "bad", root.ID); err == nil {
		t.Fatal("revoked administrator outside scope")
	}
	if _, err := s.Create(t.Context(), scoped.Token, "good", Grant{Purpose: Business, Permissions: []string{Read}, Namespaces: []string{"A"}}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.List(t.Context(), scoped.Token)
	if err != nil || len(rows) != 2 {
		t.Fatalf("scoped list count=%d err=%v", len(rows), err)
	}
	events, err := s.Audit(t.Context(), scoped.Token)
	if err != nil || len(events) != 2 {
		t.Fatalf("scoped event count=%d err=%v", len(events), err)
	}
}

func TestConcurrentRotation(t *testing.T) {
	s, root := fixture(t)
	initial, err := s.Authenticate("test-data", Business)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	successes := make(chan string, 12)
	for range cap(successes) {
		wg.Go(func() {
			next, err := s.Rotate(t.Context(), root, "rotate", initial.ID)
			if err == nil {
				successes <- next.Secret
			}
		})
	}
	wg.Wait()
	if len(successes) != 1 {
		t.Fatalf("%d rotations succeeded", len(successes))
	}
	if _, err := s.Authenticate("test-data", Business); err == nil {
		t.Fatal("old credential still valid")
	}
	if _, err := s.Authenticate(<-successes, Business); err != nil {
		t.Fatal(err)
	}
}

func TestRollbackWhenAuditFails(t *testing.T) {
	s, root := fixture(t)
	if err := s.db.Migrator().DropTable(&audit.Event{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rotate(t.Context(), root, "rotate", root.ID); err == nil {
		t.Fatal("expected audit failure")
	}
	if _, err := s.Authenticate("test-admin", Admin); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := s.db.Model(&Token{}).Where("revoked_at IS NOT NULL").Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("revoked rows=%d err=%v", count, err)
	}
}

func TestUnclaimedCredentialExpires(t *testing.T) {
	state := t.TempDir()
	if err := saveBootstrap(state, "never-read"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(state, bootstrapName)
	past := time.Now().Add(-claimLifetime - time.Second)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
	ExpireBootstrap(state)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("expired file retained")
	}
}

func TestPendingTokenMutationDoesNotBlockAuthentication(t *testing.T) {
	s, root := fixture(t)
	db, err := s.db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	before := db.Stats().WaitCount
	changed := make(chan error, 1)
	go func() {
		_, err := s.Rotate(t.Context(), root, "slow", root.ID)
		changed <- err
	}()
	deadline := time.Now().Add(3 * time.Second)
	for db.Stats().WaitCount == before && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if db.Stats().WaitCount == before {
		t.Fatal("rotation did not reach database")
	}
	checked := make(chan error, 1)
	go func() {
		_, err := s.Authenticate("test-data", Business)
		checked <- err
	}()
	select {
	case err := <-checked:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("read-only authentication waited on a database write")
	}
	conn.Close()
	if err := <-changed; err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate("test-admin", Admin); err == nil {
		t.Fatal("old administrator still active")
	}
}
