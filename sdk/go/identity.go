package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// Identity selects a workspace independently of the bearer credential.
type Identity struct {
	ID        string `json:"identity"`
	Namespace string `json:"namespace,omitempty"`
}

func NewIdentity(id string) Identity               { return Identity{ID: id} }
func ScopedIdentity(namespace, id string) Identity { return Identity{ID: id, Namespace: namespace} }

func (i Identity) Validate() *Error {
	if !ValidIdentity(i.ID) {
		return BadRequest("identity must contain 1-256 visible ASCII characters without spaces")
	}
	if i.Namespace != "" && !ValidNamespace(i.Namespace) {
		return BadRequest("invalid namespace")
	}
	return nil
}

// CanonicalKey hashes the exact identity bytes. NUL cannot occur in either field.
func (i Identity) CanonicalKey() (string, error) {
	if err := i.Validate(); err != nil {
		return "", err
	}
	input := i.ID
	if i.Namespace != "" {
		input = i.Namespace + "\x00" + input
	}
	sum := sha256.Sum256([]byte(input))
	return hex.EncodeToString(sum[:]), nil
}

// ValidKey reports whether key is a canonical storage key produced by
// CanonicalKey.
func ValidKey(key string) bool {
	if len(key) != sha256.Size*2 || strings.ToLower(key) != key {
		return false
	}
	_, err := hex.DecodeString(key)
	return err == nil
}

// ValidIdentity accepts opaque visible ASCII identifiers.
func ValidIdentity(token string) bool {
	if token == "" || len(token) > 256 {
		return false
	}
	for _, r := range token {
		if r < 0x21 || r > 0x7e {
			return false
		}
	}
	return true
}
