package contract

import "testing"

func TestCapabilityRoundTrip(t *testing.T) {
	seen := CapMask(0)
	for _, c := range capabilities {
		if c.bit == 0 || seen&c.bit != 0 || c.bit&(c.bit-1) != 0 {
			t.Fatalf("invalid bit: %+v", c)
		}
		seen |= c.bit
		sys, bit, ok := ObjectActionBit("", c.object, c.action)
		if !ok || bit != c.bit || sys != c.system {
			t.Fatalf("action: %+v", c)
		}
		if c.name == "" {
			continue
		}
		system, obj, act, ok := PermissionAction(c.name)
		if !ok || system != sys || obj != c.object || act != c.action {
			t.Fatalf("permission: %+v", c)
		}
		system, b, ok := PermissionBit(c.name)
		if !ok || system != sys || b != bit {
			t.Fatalf("bit: %+v", c)
		}
	}
	for _, name := range MasterPermissions() {
		if _, _, ok := PermissionBit(name); !ok {
			t.Fatalf("unmapped master permission %q", name)
		}
	}
	if _, _, ok := PermissionBit(""); ok {
		t.Fatal("empty permission")
	}
	if sys, _, ok := ObjectActionBit(DomainSystem, "?", "?"); !sys || ok {
		t.Fatal("unknown system action")
	}
}
