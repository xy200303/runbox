// Package settings stores runtime overrides independently of deployment defaults.
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"gorm.io/gorm"

	"github.com/xy200303/runbox/internal/audit"
	"github.com/xy200303/runbox/internal/resource"
	"github.com/xy200303/runbox/sdk/go"
)

// A nil field inherits from the environment. Zero explicitly disables queuing
// or removes an additional per-identity limit.
type Overrides struct {
	RetentionSeconds       *int `json:"retention_seconds,omitempty"`
	SweepIntervalSeconds   *int `json:"sweep_interval_seconds,omitempty"`
	MinFreeBytes           *int `json:"min_free_bytes,omitempty"`
	MinFreeInodes          *int `json:"min_free_inodes,omitempty"`
	MaxConcurrency         *int `json:"max_concurrency,omitempty"`
	MaxIdentityConcurrency *int `json:"max_identity_concurrency,omitempty"`
	MaxQueue               *int `json:"max_queue,omitempty"`
}

type record struct {
	ID        int `gorm:"primaryKey;autoIncrement:false"`
	Overrides `gorm:"embedded"`
}

func (record) TableName() string { return "runtime_settings" }

func (o Overrides) apply(l resource.Limits) resource.Limits {
	if o.RetentionSeconds != nil {
		l.RetentionSeconds = *o.RetentionSeconds
	}
	if o.SweepIntervalSeconds != nil {
		l.SweepIntervalSeconds = *o.SweepIntervalSeconds
	}
	if o.MinFreeBytes != nil {
		l.MinFreeBytes = *o.MinFreeBytes
	}
	if o.MinFreeInodes != nil {
		l.MinFreeInodes = *o.MinFreeInodes
	}
	if o.MaxConcurrency != nil {
		l.MaxConcurrency = *o.MaxConcurrency
	}
	if o.MaxIdentityConcurrency != nil {
		l.MaxIdentityConcurrency = *o.MaxIdentityConcurrency
	}
	if o.MaxQueue != nil {
		l.MaxQueue = *o.MaxQueue
	}
	return l
}

type View struct {
	Defaults  resource.Limits   `json:"defaults"`
	Overrides Overrides         `json:"overrides"`
	Effective resource.Snapshot `json:"effective"`
}

type Service struct {
	mu        sync.Mutex
	db        *gorm.DB
	defaults  resource.Limits
	overrides Overrides
	admission *resource.Admission
}

func Open(db *gorm.DB, defaults resource.Limits) (*Service, error) {
	if err := db.AutoMigrate(&record{}, &policyRecord{}); err != nil {
		return nil, err
	}
	var current record
	err := db.Where("id = ?", 1).First(&current).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	l := current.apply(defaults)
	if err := l.Validate(); err != nil {
		return nil, err
	}

	svc := &Service{db: db, defaults: defaults, overrides: current.Overrides, admission: resource.New(l)}
	if err := svc.restorePolicies(); err != nil {
		return nil, err
	}
	return svc, nil
}

func (s *Service) Admission() *resource.Admission { return s.admission }
func (s *Service) View() View {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.view()
}
func (s *Service) view() View {
	return View{Defaults: s.defaults, Overrides: s.overrides, Effective: s.admission.Snapshot()}
}

// A JSON null resets an override. Unknown keys and empty patches are rejected.
func (s *Service) Update(ctx context.Context, actor, requestID string, patch map[string]*int) (View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(patch) == 0 {
		return View{}, sandbox.BadRequest("empty settings change")
	}
	next := s.overrides
	for name, v := range patch {
		switch name {
		case "retention_seconds", "sweep_interval_seconds":
			if v != nil && *v <= 0 {
				return View{}, sandbox.BadRequest("cleanup durations must be positive")
			}
			if name == "retention_seconds" {
				next.RetentionSeconds = v
			} else {
				next.SweepIntervalSeconds = v
			}
		case "min_free_bytes":
			next.MinFreeBytes = v
		case "min_free_inodes":
			next.MinFreeInodes = v
		case "max_concurrency":
			next.MaxConcurrency = v
		case "max_identity_concurrency":
			next.MaxIdentityConcurrency = v
		case "max_queue":
			next.MaxQueue = v
		default:
			return View{}, sandbox.BadRequest("unknown or non-runtime setting")
		}
	}
	limits := next.apply(s.defaults)
	if err := limits.Validate(); err != nil {
		return View{}, err
	}
	changes, _ := json.Marshal(patch)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&record{ID: 1, Overrides: next}).Error; err != nil {
			return err
		}
		return audit.Record(tx, audit.Event{Actor: actor, RequestID: requestID, Action: "settings.update", Target: "admission", Changes: string(changes)})
	})
	if err != nil {
		return View{}, err
	}

	if err := s.admission.Configure(limits); err != nil {
		return View{}, err
	}
	s.overrides = next
	return s.view(), nil
}
