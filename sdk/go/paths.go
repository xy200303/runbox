package sandbox

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// ValidNamespace reports whether s can be used as a namespace.
// It is deliberately strict: sanitising identity values silently maps
// distinct callers onto one workspace, which would break isolation.
func ValidNamespace(s string) bool {
	if s == "" || len(s) > 128 || s == "." || s == ".." {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

// NormalizeRel validates a workspace path without changing its bytes.
func NormalizeRel(p string) (string, error) {
	if p == "" || !utf8.ValidString(p) || strings.ContainsRune(p, '\\') || (len(p) >= 2 && p[1] == ':' && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z'))) {
		return "", BadRequest("expected a UTF-8 relative path using forward slashes")
	}
	if strings.IndexFunc(p, unicode.IsControl) >= 0 {
		return "", BadRequest("path contains control characters")
	}
	for part := range strings.SplitSeq(p, "/") {
		if part == "" || part == "." || part == ".." {
			return "", BadRequest("invalid path segment")
		}
	}
	return p, nil
}
