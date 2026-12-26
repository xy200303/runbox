package service

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/xy200303/runbox/internal/daemon/module/policy/contract"
	"github.com/xy200303/runbox/internal/shared/admission"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type Store interface {
	LoadState() (contract.Overrides, map[admission.Scope]sandbox.PolicyValues, error)
	SaveOverrides(ctx context.Context, next contract.Overrides, audit contract.AuditEvent) error
	SavePolicy(ctx context.Context, scope admission.Scope, next sandbox.PolicyValues, audit contract.AuditEvent) error
	RecordAudit(ctx context.Context, e contract.AuditEvent) error
	ListAudit(ctx context.Context, covers func([]string) bool, limit int) ([]contract.AuditEvent, error)
	ListAuditScoped(ctx context.Context, covers func(group string, namespaces []string) bool, limit int) ([]contract.AuditEvent, error)
}

func applyOverrides(o contract.Overrides, l admission.Limits) admission.Limits {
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

type Service struct {
	mu        sync.Mutex
	store     Store
	defaults  admission.Limits
	overrides contract.Overrides
	admission *admission.Admission
}

func Open(store Store, defaults admission.Limits) (*Service, error) {
	overrides, policies, err := store.LoadState()
	if err != nil {
		return nil, err
	}
	l := applyOverrides(overrides, defaults)
	if err := l.Validate(); err != nil {
		return nil, err
	}
	adm := admission.New(l)
	for scope, fields := range policies {
		adm.Publish(scope, fields)
	}
	return &Service{
		store:     store,
		defaults:  defaults,
		overrides: overrides,
		admission: adm,
	}, nil
}

func (s *Service) Admission() *admission.Admission { return s.admission }

func (s *Service) View() contract.View {
	s.mu.Lock()
	defer s.mu.Unlock()
	return contract.View{
		Defaults:  s.defaults,
		Overrides: s.overrides,
		Effective: s.admission.Snapshot(),
	}
}

func (s *Service) Update(ctx context.Context, actor, requestID string, patch map[string]*int) (contract.View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(patch) == 0 {
		return contract.View{}, sandbox.BadRequest("empty settings change")
	}
	next := s.overrides
	for name, v := range patch {
		switch name {
		case "retention_seconds", "sweep_interval_seconds":
			if v != nil && *v <= 0 {
				return contract.View{}, sandbox.BadRequest("cleanup durations must be positive")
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
			return contract.View{}, sandbox.BadRequest("unknown setting: " + name)
		}
	}
	effective := applyOverrides(next, s.defaults)
	if err := effective.Validate(); err != nil {
		return contract.View{}, err
	}
	changes, _ := json.Marshal(patch)
	ev := contract.AuditEvent{
		Actor:     actor,
		RequestID: requestID,
		Action:    "settings.update",
		Target:    "runtime",
		Changes:   string(changes),
	}
	if err := s.store.SaveOverrides(ctx, next, ev); err != nil {
		return contract.View{}, err
	}
	if err := s.admission.Configure(effective); err != nil {
		return contract.View{}, err
	}
	s.overrides = next
	return contract.View{
		Defaults:  s.defaults,
		Overrides: s.overrides,
		Effective: s.admission.Snapshot(),
	}, nil
}

func (s *Service) RulesFor(t admission.Scope) sandbox.PolicyValues {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.admission.Overrides(t)
}

func (s *Service) UpdatePolicy(
	ctx context.Context,
	t admission.Scope,
	actor, requestID string,
	patch sandbox.PolicyPatch,
	capabilities contract.Capabilities,
	onChanged func(context.Context, admission.Scope) error,
) (sandbox.ResourcePolicy, error) {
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
		if err := admission.ValidateField(k, n); err != nil {
			return empty, err
		}
		if v == nil {
			delete(next, k)
		} else {
			next[k] = n
		}
	}
	var check admission.Budget
	for k, n := range next {
		switch k {
		case "memory_high_bytes", "memory_max_bytes", "memory_swap_max_bytes", "cpu_millis", "cpu_weight", "pids_max":
			if n > 0 || k == "memory_swap_max_bytes" {
				check.Kernel.MemoryMax = 1
			}
		case "network_mode", "network_ingress_bytes_per_second", "network_egress_bytes_per_second":
			if n > 0 {
				check.Kernel.Network.Mode = 1
			}
		}
	}
	if check.Kernel.Required() && !capabilities.Kernel {
		return empty, sandbox.Conflict("missing_capability", "per-identity kernel controls are unavailable; configure space container limits instead")
	}
	if check.Kernel.Network.Required() && !capabilities.Network {
		return empty, sandbox.Conflict("missing_capability", "per-identity network filters are unavailable; use space network_none instead")
	}

	changes, _ := json.Marshal(patch)
	ev := contract.AuditEvent{
		Actor:     actor,
		RequestID: requestID,
		Action:    "policy.update",
		Target:    t.Target(),
		Changes:   string(changes),
	}
	if t.Namespace != "" {
		ev.Namespaces = []string{t.Namespace}
	}
	if err := s.store.SavePolicy(ctx, t, next, ev); err != nil {
		return empty, err
	}
	if onChanged != nil {
		if err := onChanged(ctx, t); err != nil {
			return empty, err
		}
	}
	s.admission.Publish(t, next)
	result := s.admission.Policy(t)
	result.KernelAvailable = capabilities.Kernel
	result.NetworkAvailable = capabilities.Network
	return result, nil
}

func (s *Service) RecordAudit(ctx context.Context, e contract.AuditEvent) error {
	return s.store.RecordAudit(ctx, e)
}

func (s *Service) ListAudit(ctx context.Context, covers func([]string) bool) ([]contract.AuditEvent, error) {
	return s.store.ListAudit(ctx, covers, 100)
}

func (s *Service) ListAuditScoped(ctx context.Context, covers func(group string, namespaces []string) bool) ([]contract.AuditEvent, error) {
	return s.store.ListAuditScoped(ctx, covers, 100)
}
