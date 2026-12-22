package settings

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/xy200303/runbox/internal/audit"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/sdk/go"
	"gorm.io/gorm"
)

type policyRecord struct {
	Target    string `gorm:"primaryKey"`
	Namespace string `gorm:"index"`
	Subject   string
	Fields    sandbox.PolicyValues `gorm:"serializer:json"`
}

func (policyRecord) TableName() string { return "resource_policies" }

func (s *Service) restorePolicies() error {
	var rows []policyRecord
	if err := s.db.Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		t := resource.Scope{Namespace: row.Namespace, Key: row.Subject}
		if t.Target() != row.Target || t.Namespace != "" && !sandbox.ValidNamespace(t.Namespace) || t.Key != "" && !sandbox.ValidKey(t.Key) {
			return errors.New("invalid stored policy target")
		}
		for k, n := range row.Fields {
			if err := resource.ValidateField(k, n); err != nil {
				return err
			}
		}
		s.admission.Publish(t, row.Fields)
	}
	return nil
}

// RulesFor is used only when distributing or refreshing an assignment.
// The update transaction and publication must be observed together.
func (s *Service) RulesFor(t resource.Scope) sandbox.PolicyValues {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.admission.Overrides(t)
}

// Invalidate runs in the policy and audit transaction on a controller.
type Invalidate func(*gorm.DB, resource.Scope) error

func (s *Service) UpdatePolicy(ctx context.Context, t resource.Scope, actor, request string, patch sandbox.PolicyPatch, capabilities resource.Capabilities, invalidate Invalidate) (sandbox.ResourcePolicy, error) {
	var empty sandbox.ResourcePolicy
	if len(patch) == 0 {
		return empty, sandbox.BadRequest("empty policy change")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.admission.Policy(t)
	next := current.Overrides
	for k, v := range patch {
		var n int64
		if v != nil {
			n = *v
		}
		if err := resource.ValidateField(k, n); err != nil {
			return empty, err
		}
		if v == nil {
			delete(next, k)
		} else {
			next[k] = n
		}
	}
	if err := capabilities.Check(next); err != nil {
		return empty, err
	}
	changes, _ := json.Marshal(patch)
	record := policyRecord{Target: t.Target(), Namespace: t.Namespace, Subject: t.Key, Fields: next}
	event := audit.Event{Actor: actor, RequestID: request, Action: "policy.update", Target: record.Target, Changes: string(changes)}
	if t.Namespace != "" {
		event.Namespaces = []string{t.Namespace}
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if len(next) == 0 {
			if err := tx.Delete(&record).Error; err != nil {
				return err
			}
		} else if err := tx.Save(&record).Error; err != nil {
			return err
		}
		if invalidate != nil {
			if err := invalidate(tx, t); err != nil {
				return err
			}
		}
		return audit.Record(tx, event)
	})
	if err != nil {
		return empty, err
	}
	s.admission.Publish(t, next)
	result := s.admission.Policy(t)
	result.KernelAvailable = capabilities.Kernel
	result.NetworkAvailable = capabilities.Network
	return result, nil
}
