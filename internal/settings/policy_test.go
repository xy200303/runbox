package settings

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/xy200303/runbox/internal/audit"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/internal/store"
	"github.com/xy200303/runbox/sdk/go"
	"gorm.io/gorm"
)

func TestPolicyTransactionAndRestart(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	open := func() *Service {
		t.Helper()
		svc, err := Open(db.DB(), resource.Limits{})
		if err != nil {
			t.Fatal(err)
		}
		return svc
	}
	s := open()
	ns := resource.Scope{Namespace: "acme"}
	update := func(p sandbox.PolicyPatch, invalidate Invalidate) error {
		_, err := s.UpdatePolicy(t.Context(), ns, "operator", "request", p, resource.Capabilities{}, invalidate)
		return err
	}
	val := int64(12345)
	patch := sandbox.PolicyPatch{"max_upload_bytes": &val}
	if err := update(patch, nil); err == nil {
		t.Fatal("missing audit table should abort")
	}
	if err := db.DB().AutoMigrate(&audit.Event{}); err != nil {
		t.Fatal(err)
	}
	if err := update(patch, func(*gorm.DB, resource.Scope) error { return errors.New("lease failure") }); err == nil {
		t.Fatal("invalidation failure must abort")
	}
	if err := update(sandbox.PolicyPatch{"memory_max_bytes": &val, "max_upload_bytes": &val}, nil); err == nil {
		t.Fatal("unsupported policy committed")
	}
	if len(s.RulesFor(ns)) != 0 || len(open().RulesFor(ns)) != 0 {
		t.Fatal("partial publication")
	}
	if err := update(patch, nil); err != nil {
		t.Fatal(err)
	}
	s = open()
	if s.RulesFor(ns)["max_upload_bytes"] != val {
		t.Fatal("missing policy on restart")
	}
	if err := update(sandbox.PolicyPatch{"max_upload_bytes": nil}, nil); err != nil {
		t.Fatal(err)
	}
	if len(open().RulesFor(ns)) != 0 {
		t.Fatal("override survived removal")
	}
	var events []audit.Event
	if err := db.DB().Find(&events).Error; err != nil || len(events) != 2 {
		t.Fatalf("audit count %d, %v", len(events), err)
	}
	for _, e := range events {
		if e.Action != "policy.update" || e.Target != ns.Target() || len(e.Namespaces) != 1 || e.Namespaces[0] != ns.Namespace {
			t.Fatal(e)
		}
	}
}
