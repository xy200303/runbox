// Package model implements GORM persistence for cluster control-plane and worker membership tables.
package model

import (
	"context"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/database"
	"github.com/xy200303/runbox/internal/daemon/module/cluster/service"
)

func TestScopedPagingAndMigrationDecision(t *testing.T) {
	db, err := database.OpenVolume(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db)
	if err := s.db.AutoMigrate(&assignmentRow{}, &migrationRow{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i, g := range []string{"", "b", "a"} {
		row := assignmentRow{Subject: string(rune('1' + i)), Group: g, Namespace: "shared", NodeID: "src", Epoch: "old"}
		if err := s.db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, g := range []string{"a", "b"} {
		if err := s.BindAssignmentGroup(ctx, "1", g); err != nil {
			t.Fatal(err)
		}
	}
	scope := service.MonitorScope{Groups: []string{"a"}, Namespaces: []string{"shared"}}
	page, err := s.AssignmentPage(ctx, scope, "1", 1)
	if err != nil || len(page) != 1 || page[0].Subject != "3" {
		t.Fatalf("page %+v %v", page, err)
	}
	counts, err := s.NamespaceAssignmentCounts(ctx, scope)
	if err != nil || len(counts) != 1 || counts[0].Total != 2 || counts[0].GroupName != "a" {
		t.Fatalf("group count %+v %v", counts, err)
	}
	x := service.Migration{ID: "test", Subject: "1", Source: "src", SourceEpoch: "old", Target: "dst", TargetEpoch: "new", Phase: service.Copying, Deadline: time.Now()}
	if err := s.StartMigration(ctx, x); err != nil {
		t.Fatal(err)
	}
	if err := s.StartMigration(ctx, x); err == nil {
		t.Fatal("duplicate migration accepted")
	}
	x.Phase = service.Committed
	if err := s.db.Migrator().DropTable(&database.AuditRow{}); err != nil {
		t.Fatal(err)
	}
	// Missing audit table simulates a failure after updating ownership.
	if err := s.DecideMigration(ctx, x, "actor", "req", 100); err == nil {
		t.Fatal("commit without audit")
	}
	pending, err := s.PendingMigrations(ctx, time.Now())
	if err != nil || len(pending) != 1 || pending[0].Phase != service.Copying {
		t.Fatalf("journal failed rollback: %+v %v", pending, err)
	}
	if _, err := s.GetNodeAssignment(ctx, "1", "src"); err != nil {
		t.Fatal(err)
	}
	if err := s.db.AutoMigrate(&database.AuditRow{}); err != nil {
		t.Fatal(err)
	}
	stale := x
	stale.SourceEpoch = "stale"
	if err := s.DecideMigration(ctx, stale, "actor", "req", 100); err == nil {
		t.Fatal("stale source accepted")
	}
	if err := s.DecideMigration(ctx, x, "actor", "req", 100); err != nil {
		t.Fatal(err)
	}
	x.Phase = service.Aborting
	if err := s.DecideMigration(ctx, x, "actor", "req", 100); err == nil {
		t.Fatal("committed move rolled back")
	}
	if _, err := s.GetNodeAssignment(ctx, "1", "dst"); err != nil {
		t.Fatal(err)
	}
}
