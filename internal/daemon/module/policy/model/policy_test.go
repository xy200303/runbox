package model_test

import (
	"path/filepath"
	"testing"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/database"
	policymodel "github.com/xy200303/runbox/internal/daemon/module/policy/model"
	policyservice "github.com/xy200303/runbox/internal/daemon/module/policy/service"
	"github.com/xy200303/runbox/internal/shared/admission"
)

func TestOverridesPersistAndRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	dbStore, err := database.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer dbStore.Close()

	st, err := policymodel.New(dbStore)
	if err != nil {
		t.Fatal(err)
	}

	open := func(defaults admission.Limits) *policyservice.Service {
		t.Helper()
		s, err := policyservice.Open(st, defaults)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	defaults := admission.Limits{MaxConcurrency: 2, MaxQueue: 9}
	s := open(defaults)
	zero, three := 0, 3
	invalid := -1
	patch := map[string]*int{"max_queue": &zero, "max_concurrency": &three}

	if err := dbStore.DB().Migrator().DropTable(&database.AuditRow{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(t.Context(), "operator", "1", patch); err == nil {
		t.Fatal("expected audit failure")
	}
	if s.View().Effective.Limits != defaults {
		t.Fatal("partial application")
	}

	if err := dbStore.DB().AutoMigrate(&database.AuditRow{}); err != nil {
		t.Fatal(err)
	}
	s = open(defaults)
	if s.View().Effective.Limits != defaults {
		t.Fatal("failed update survived reload")
	}
	if _, err := s.Update(t.Context(), "operator", "2", patch); err != nil {
		t.Fatal(err)
	}
	if s.View().Effective.MaxConcurrency != 3 || s.View().Effective.MaxQueue != 0 {
		t.Fatal("explicit zero ignored")
	}
	s = open(admission.Limits{MaxConcurrency: 5, MaxQueue: 20})
	if s.View().Effective.MaxQueue != 0 || s.View().Effective.MaxConcurrency != 3 {
		t.Fatal("persisted values superseded")
	}
	if _, err := s.Update(t.Context(), "operator", "3", map[string]*int{"max_queue": nil}); err != nil {
		t.Fatal(err)
	}
	if s.View().Effective.MaxQueue != 20 {
		t.Fatal("reset did not restore new default")
	}
	if _, err := s.Update(t.Context(), "operator", "4", map[string]*int{"max_concurrency": &invalid}); err == nil {
		t.Fatal("invalid override accepted")
	}
	if s.View().Effective.MaxConcurrency != 3 {
		t.Fatal("invalid override replaced active settings")
	}
}
