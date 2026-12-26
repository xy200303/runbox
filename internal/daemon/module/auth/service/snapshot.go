package service

import (
	"crypto/subtle"
	"encoding/hex"
	"maps"
	"slices"
	"sort"

	"github.com/gobwas/glob"

	"github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// dummyDigest ensures constant-time comparison even when a structured token's 8-char ID does not exist.
var dummyDigest = [32]byte{
	0x9f, 0x86, 0xd0, 0x81, 0x88, 0x4c, 0x7d, 0x65,
	0x9a, 0x2f, 0xea, 0xa0, 0xc5, 0x5a, 0xd0, 0x15,
	0xa3, 0xbf, 0x4f, 0x1b, 0x2b, 0x0b, 0x82, 0x2c,
	0xd1, 0x5d, 0x6c, 0x15, 0xb0, 0xf0, 0x0a, 0x08,
}

type compiledMatcher struct {
	matchAll bool
	exact    map[string]struct{}
	globs    []*glob.Pattern
}

func compileScopeMatcher(patterns []string, emptyMatchesAll bool) compiledMatcher {
	if len(patterns) == 0 {
		return compiledMatcher{matchAll: emptyMatchesAll}
	}
	if slices.Contains(patterns, contract.DomainWildcard) {
		return compiledMatcher{matchAll: true}
	}
	var out compiledMatcher
	for _, pat := range patterns {
		if pat == "" {
			continue
		}
		if contract.HasGlobMeta(pat) {
			if g, err := glob.Compile(pat, ':'); err == nil {
				out.globs = append(out.globs, g)
			}
		} else {
			if out.exact == nil {
				out.exact = make(map[string]struct{}, len(patterns))
			}
			out.exact[pat] = struct{}{}
		}
	}
	return out
}

func (m compiledMatcher) matches(value string) bool {
	if m.matchAll {
		return true
	}
	if m.exact != nil {
		if _, ok := m.exact[value]; ok {
			return true
		}
	}
	for _, g := range m.globs {
		if g.Match(value) {
			return true
		}
	}
	return false
}

// compiledToken is an immutable precompiled entry stored inside the lock-free atomic.Pointer snapshot.
type compiledToken struct {
	token       contract.Token
	digestBytes [32]byte
	hasDigest   bool
	systemMask  contract.CapMask
	groupMask   contract.CapMask
	groups      compiledMatcher
	namespaces  compiledMatcher
}

func compileToken(t contract.Token) *compiledToken {
	sysMask, grpMask := contract.RoleCapMasks(t.Grant)
	ct := &compiledToken{
		token:      t,
		systemMask: sysMask,
		groupMask:  grpMask,
		groups:     compileScopeMatcher(t.EffectiveGroups(), t.IsSuperadmin()),
		namespaces: compileScopeMatcher(t.Namespaces, true),
	}
	if rawBytes, err := hex.DecodeString(t.Digest); err == nil && len(rawBytes) == 32 {
		copy(ct.digestBytes[:], rawBytes)
		ct.hasDigest = true
	}
	return ct
}

func (ct *compiledToken) constantTimeEqual(got [32]byte) bool {
	if !ct.hasDigest {
		subtle.ConstantTimeCompare(got[:], dummyDigest[:])
		return false
	}
	return subtle.ConstantTimeCompare(got[:], ct.digestBytes[:]) == 1
}

func (ct *compiledToken) allowsCap(dom string, systemScoped bool, required contract.CapMask) bool {
	if required == 0 {
		return true
	}
	if systemScoped || dom == contract.DomainSystem {
		return ct.systemMask.Has(required)
	}
	if !ct.groupMask.Has(required) {
		return false
	}
	if dom == "" {
		dom = contract.DefaultGroup
	}
	return ct.groups.matches(dom)
}

// authSnapshot is an immutable Copy-on-Write authorization table swapped via sync/atomic.Pointer.
// Data-plane reads perform zero mutex locks, zero reflection, and zero heap allocations.
type authSnapshot struct {
	byID       map[string]*compiledToken
	byDigest   map[[32]byte]*compiledToken
	byHex      map[string]*compiledToken
	groups     map[string]sandbox.GroupInfo
	groupNames []string
}

func buildAuthSnapshot(tokens map[string]contract.Token, groups map[string]sandbox.GroupInfo, roToken *contract.Token) *authSnapshot {
	capHint := len(tokens) + 1
	snap := &authSnapshot{
		byID:       make(map[string]*compiledToken, capHint),
		byDigest:   make(map[[32]byte]*compiledToken, capHint),
		byHex:      make(map[string]*compiledToken, capHint),
		groups:     maps.Clone(groups),
		groupNames: make([]string, 0, len(groups)),
	}
	for name := range groups {
		snap.groupNames = append(snap.groupNames, name)
	}
	sort.Strings(snap.groupNames)

	register := func(tok contract.Token) {
		if len(tok.EffectiveGroups()) == 1 && !contract.HasGlobMeta(tok.EffectiveGroups()[0]) {
			if gInfo, ok := groups[tok.EffectiveGroups()[0]]; ok && gInfo.Name != contract.DefaultGroup {
				tok.SpaceSpec = gInfo.GroupSpec
			}
		}
		ct := compileToken(tok)
		if existing := snap.byID[tok.ID]; existing == nil || tok.RevokedAt == nil {
			snap.byID[tok.ID] = ct
		}
		if ct.hasDigest {
			snap.byDigest[ct.digestBytes] = ct
		}
		if tok.Digest != "" {
			snap.byHex[tok.Digest] = ct
		}
	}

	if roToken != nil {
		register(*roToken)
	}
	for _, tok := range tokens {
		register(tok)
	}
	return snap
}
