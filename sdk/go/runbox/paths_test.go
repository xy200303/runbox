package runbox

import (
	"strings"
	"testing"
)

func mustKey(t *testing.T, identity Identity) string {
	t.Helper()
	key, err := identity.CanonicalKey()
	if err != nil {
		t.Fatalf("canonical key: %v", err)
	}
	return key
}

func TestIdentityCanonicalKey(t *testing.T) {
	for _, tc := range []struct{ namespace, want string }{
		{"", "2bd806c97f0e00af1a1fc3328fa763a9269723c8db8fac4f93af71db186d6e90"},
		{"company-a", "47219734f1e98932d772e12386deb0aee2fcb36b87a00b4cf0e4e874b3ecd0fe"},
		{"company-b", "5dea543f1043e2684db76f60a27f47ddd5ae656cabf3c2f8667891ea945a26b9"},
	} {
		got := mustKey(t, Identity{Namespace: tc.namespace, ID: "alice"})
		if got != tc.want || !ValidKey(got) {
			t.Fatalf("namespace %q: %s", tc.namespace, got)
		}
	}
	for _, id := range []Identity{
		NewIdentity(""),
		NewIdentity(" alice"),
		NewIdentity("a b"),
		NewIdentity("alice\x00b"),
		NewIdentity(strings.Repeat("x", 257)),
		ScopedIdentity("..", "a"),
		ScopedIdentity("a/b", "c"),
	} {
		if _, err := id.CanonicalKey(); err == nil {
			t.Errorf("unexpected valid identity: %q", id)
		}
	}
	if !ValidIdentity(strings.Repeat("~", 256)) || !ValidIdentity("a:b/c") {
		t.Fatal("invalid opaque identifier handling")
	}
	// Group canonical key compatibility: "default" matches unscoped group; non-default group isolates key.
	defaultGroupKey := mustKey(t, GroupScopedIdentity("default", "company-a", "alice"))
	if defaultGroupKey != "47219734f1e98932d772e12386deb0aee2fcb36b87a00b4cf0e4e874b3ecd0fe" {
		t.Fatalf("default group broke canonical key compatibility: %s", defaultGroupKey)
	}
	uniKey := mustKey(t, GroupScopedIdentity("uni-agent", "company-a", "alice"))
	if uniKey == defaultGroupKey || !ValidKey(uniKey) {
		t.Fatalf("non-default group did not isolate canonical key: %s", uniKey)
	}
	if _, err := GroupScopedIdentity("bad/group", "company-a", "alice").CanonicalKey(); err == nil {
		t.Fatal("expected invalid group name to fail CanonicalKey")
	}
}

func TestNormalizeRel(t *testing.T) {
	for _, input := range []string{"out/a.txt", "报表/八月.xlsx", "a b.txt", " leading space", "%2e%2e/file", "x/y/z"} {
		if got, err := NormalizeRel(input); err != nil || got != input {
			t.Errorf("changed %q to %q: %v", input, got, err)
		}
	}
	for _, input := range []string{"", ".", "..", "../x", "/etc/passwd", "a\\b", "C:/x", "a/../b", "a/./b", "a//b", "./f", "a/", "a\x00b", "a\rb", "x\xff"} {
		if _, err := NormalizeRel(input); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
}

func TestValidNamespace(t *testing.T) {
	for _, value := range []string{"t1", "tenant-1", "user_1", "a.b", "UPPER"} {
		if !ValidNamespace(value) {
			t.Fatalf("%q should be valid", value)
		}
	}
	for _, value := range []string{"", ".", "..", "a/b", "a b", "a\\b", strings.Repeat("a", 129)} {
		if ValidNamespace(value) {
			t.Fatalf("%q should be invalid", value)
		}
	}
}
