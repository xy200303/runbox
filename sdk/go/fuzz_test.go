package sandbox

import (
	"strings"
	"testing"
)

func FuzzNormalizeRel(f *testing.F) {
	for _, seed := range []string{
		"out/a.txt",
		"../x",
		"/etc/passwd",
		"",
		`a\b`,
		"a/../b",
		"报表/八月.xlsx",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		normalized, err := NormalizeRel(input)
		if err != nil {
			return
		}
		if normalized != input || strings.HasPrefix(normalized, "/") {
			t.Fatalf("absolute path escaped: %q", normalized)
		}
		for _, segment := range strings.Split(normalized, "/") {
			if segment == ".." {
				t.Fatalf("traversal escaped: %q", normalized)
			}
		}
	})
}

func FuzzValidNamespace(f *testing.F) {
	for _, seed := range []string{"ns", "user-1", "a/b", "", "..", strings.Repeat("a", 65)} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, input string) {
		valid := ValidNamespace(input)
		if valid {
			if input == "" || input == "." || input == ".." {
				t.Fatalf("accepted special identity %q", input)
			}
			for _, r := range input {
				switch {
				case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
					r == '-', r == '_', r == '.':
				default:
					t.Fatalf("accepted identity with %q", r)
				}
			}
		}
	})
}
