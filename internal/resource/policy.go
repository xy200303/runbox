package resource

import (
	"maps"

	"github.com/xy200303/runbox/sdk/go"
)

// A Scope may include the verified parent namespace of an identity. It is
// resolved by the service, never taken from a caller-supplied hash prefix.
type Scope struct{ Namespace, Key string }

func (t Scope) Kind() string {
	if t.Key != "" {
		return "identity"
	}
	if t.Namespace != "" {
		return "namespace"
	}
	return "default"
}
func (t Scope) Target() string {
	if t.Key != "" {
		return "identity:" + t.Key
	}
	if t.Namespace != "" {
		return "namespace:" + t.Namespace
	}
	return "default"
}

type KernelLimits struct {
	Network     NetworkLimits
	MemoryHigh  int64
	MemoryMax   int64
	SwapMax     int64
	SwapLimited bool
	CPUMillis   int64
	CPUWeight   int64
	PIDs        int64
}

func (k KernelLimits) Required() bool { return k != (KernelLimits{}) }

type Budget struct {
	Concurrency            int
	UploadBytes            int64
	StdoutBytes            int
	TimeoutSeconds         int64
	SessionIdleSeconds     int64
	SessionLifetimeSeconds int64
	IsolationMode          int64
	ContainerRuntime       int64
	IdleTTLSeconds         int64
	Kernel                 KernelLimits
}

func (b Budget) Upload(maximum int64) int64 {
	if b.UploadBytes > 0 {
		return min(maximum, b.UploadBytes)
	}
	return maximum
}

func (b Budget) Stdout(maximum int) int {
	if b.StdoutBytes > 0 {
		return min(maximum, b.StdoutBytes)
	}
	return maximum
}

func ValidateField(name string, n int64) error {
	invalid := sandbox.BadRequest("invalid resource policy field: " + name)
	if n < 0 || n > 1<<53-1 {
		return invalid
	}
	switch name {
	case "network_mode":
		if n > sandbox.NetworkPublic {
			return invalid
		}
	case "network_ingress_bytes_per_second", "network_egress_bytes_per_second":
		if n > 10_000_000_000 {
			return invalid
		}
	case "max_identity_concurrency":
		if n > 4096 {
			return invalid
		}
	case "max_timeout_seconds", "max_session_idle_seconds", "max_session_lifetime_seconds":
		if n > 9223372036 {
			return invalid
		}
	case "max_upload_bytes", "memory_swap_max_bytes":
	case "memory_high_bytes", "memory_max_bytes":
		if n > 0 && n < 4096 {
			return invalid
		}
	case "max_stdout_bytes":
		if n > 1<<31-1 || n > 0 && n < 1024 {
			return invalid
		}
	case "cpu_millis":
		if n > 0 && n < 10 || n > 1<<31-1 {
			return invalid
		}
	case "cpu_weight":
		if n > 10000 {
			return invalid
		}
	case "pids_max":
		if n > 1<<31-1 {
			return invalid
		}
	case "isolation_mode":
		if n > sandbox.PolicyIsolationEphemeral {
			return invalid
		}
	case "container_runtime":
		if n > sandbox.PolicyRuntimeRunsc {
			return invalid
		}
	case "idle_ttl_seconds":
		if n > 86400 || (n > 0 && n < 5) {
			return invalid
		}
	default:
		return sandbox.BadRequest("unknown resource policy field")
	}
	return nil
}

func (b *Budget) apply(values sandbox.PolicyValues) {
	for name, n := range values {
		switch name {
		case "network_mode":
			b.Kernel.Network.Mode = uint32(n)
		case "network_ingress_bytes_per_second":
			b.Kernel.Network.Ingress = uint64(n)
		case "network_egress_bytes_per_second":
			b.Kernel.Network.Egress = uint64(n)
		case "max_identity_concurrency":
			b.Concurrency = int(n)
		case "max_upload_bytes":
			b.UploadBytes = n
		case "max_stdout_bytes":
			b.StdoutBytes = int(n)
		case "max_session_idle_seconds":
			b.SessionIdleSeconds = n
		case "max_session_lifetime_seconds":
			b.SessionLifetimeSeconds = n
		case "max_timeout_seconds":
			b.TimeoutSeconds = n
		case "memory_high_bytes":
			b.Kernel.MemoryHigh = n
		case "memory_max_bytes":
			b.Kernel.MemoryMax = n
		case "memory_swap_max_bytes":
			b.Kernel.SwapLimited = true
			b.Kernel.SwapMax = n
		case "cpu_millis":
			b.Kernel.CPUMillis = n
		case "cpu_weight":
			b.Kernel.CPUWeight = n
		case "pids_max":
			b.Kernel.PIDs = n
		case "isolation_mode":
			b.IsolationMode = n
		case "container_runtime":
			b.ContainerRuntime = n
		case "idle_ttl_seconds":
			b.IdleTTLSeconds = n
		}
	}
}

func NeedsNetwork(values sandbox.PolicyValues) bool {
	var b Budget
	b.apply(values)
	return b.Kernel.Network.Required()
}
func NeedsKernel(values sandbox.PolicyValues) bool {
	var b Budget
	b.apply(values)
	return b.Kernel.Required()
}

// The maps change only on policy publication. No database access, allocation,
// per-identity execution lock or request queue is required for a lookup.
func (a *Admission) budget(key, namespace string) Budget {
	b := Budget{Concurrency: a.state.MaxIdentityConcurrency}
	if len(a.rules) == 0 {
		return b
	}
	b.apply(a.rules[Scope{}])
	if namespace != "" {
		b.apply(a.rules[Scope{Namespace: namespace}])
	}
	b.apply(a.rules[Scope{Namespace: namespace, Key: key}])
	return b
}

// EffectiveBudget returns the merged policy budget for an identity without acquiring a slot.
func (a *Admission) EffectiveBudget(key, namespace string) Budget {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.budget(key, namespace)
}

// JobPolicyChanged compares the execution limits captured at admission.
func (a *Admission) JobPolicyChanged(key, namespace string, initial Budget) bool {
	a.mu.Lock()
	current := a.budget(key, namespace)
	a.mu.Unlock()
	return initial.Kernel != current.Kernel || initial.TimeoutSeconds != current.TimeoutSeconds || initial.StdoutBytes != current.StdoutBytes
}

func (a *Admission) Policy(t Scope) sandbox.ResourcePolicy {
	a.mu.Lock()
	defer a.mu.Unlock()
	view := sandbox.ResourcePolicy{Scope: t.Kind(), Namespace: t.Namespace, IdentityHash: t.Key, Overrides: sandbox.PolicyValues{}, Effective: sandbox.PolicyValues{"max_identity_concurrency": int64(a.state.MaxIdentityConcurrency)}, Sources: map[string]string{"max_identity_concurrency": "gateway"}}
	layers := []Scope{{}}
	if t.Namespace != "" {
		layers = append(layers, Scope{Namespace: t.Namespace})
	}
	if t.Key != "" {
		layers = append(layers, t)
	}
	for _, l := range layers {
		for k, v := range a.rules[l] {
			view.Effective[k] = v
			view.Sources[k] = l.Kind()
		}
	}
	maps.Copy(view.Overrides, a.rules[t])
	return view
}

// A Worker receives only the overrides of its own assigned identities. Leave
// the gateway fallback out so global runtime settings can change independently.
func (a *Admission) Overrides(t Scope) sandbox.PolicyValues {
	v := a.Policy(t)
	if v.Sources["max_identity_concurrency"] == "gateway" {
		delete(v.Effective, "max_identity_concurrency")
	}
	return v.Effective
}

func (a *Admission) Publish(t Scope, values sandbox.PolicyValues) {
	next := maps.Clone(values)
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(next) == 0 {
		delete(a.rules, t)
	} else {
		if a.rules == nil {
			a.rules = map[Scope]sandbox.PolicyValues{}
		}
		a.rules[t] = next
	}
	a.dispatch()
}
