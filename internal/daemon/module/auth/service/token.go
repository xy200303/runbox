package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type Bootstrap struct {
	MasterToken   string
	BusinessToken string
	ReadOnlyToken string
}

// TokenStore defines atomic persistence operations implemented by auth/model.
type TokenStore interface {
	BootstrapAndLoad(ctx context.Context, masterCred *contract.Credential, masterRawDigest string, masterGrant contract.Grant) ([]contract.Token, []sandbox.GroupInfo, error)
	FlushLastUsed(pending map[string]time.Time) error
	ListAll(ctx context.Context) ([]contract.Token, error)
	ListGroups(ctx context.Context) ([]sandbox.GroupInfo, error)
	CreateGroup(ctx context.Context, actorID, requestID string, spec sandbox.GroupSpec) (sandbox.GroupInfo, error)
	UpdateGroup(ctx context.Context, actorID, requestID, name string, patch sandbox.GroupPatch) (sandbox.GroupInfo, error)
	DeleteGroup(ctx context.Context, actorID, requestID, name string) error
	GroupCounts(ctx context.Context) (map[string]int, error)
	UpdateToken(ctx context.Context, actor contract.Token, requestID, idOrName string, patch sandbox.TokenPatch) (contract.Token, *sandbox.GroupInfo, error)
	ChangeToken(ctx context.Context, actor contract.Token, requestID, action, idOrName string, g contract.Grant, legacySpaceCreate bool, graceSeconds int, issueFn func(contract.Grant, bool) contract.Credential) (old contract.Token, next contract.Credential, upsertedGroup *sandbox.GroupInfo, err error)
	ActiveRevokedIDs(ctx context.Context, since time.Time) ([]string, error)
	IsTokenActive(ctx context.Context, tokenID string) (bool, error)
}

type Service struct {
	beginGroupDelete func(string) (func(), error)
	// snapshot holds the immutable lock-free authorization table for O(1) data-plane lookups.
	snapshot  atomic.Pointer[authSnapshot]
	mutations sync.Mutex
	usageMu   sync.Mutex
	flushMu   sync.Mutex
	store     TokenStore
	active    map[string]contract.Token
	groups    map[string]sandbox.GroupInfo
	readOnly  *contract.Token
	used      map[string]time.Time
}

var _ contract.Authenticator = (*Service)(nil)

func Digest(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func randomHex8() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// IssueCredential mints a structured "rb_<8hex>_<secret>" credential with public ID "tok_<8hex>".
func IssueCredential(g contract.Grant, isMaster bool, value string) contract.Credential {
	var pubID string
	if value == "" {
		pubID = randomHex8()
		value = "rb_" + pubID + "_" + rand.Text() + rand.Text()
	} else if parsedID, ok := contract.ParseStructuredToken(value); ok {
		pubID = parsedID
	} else {
		pubID = randomHex8()
	}
	return contract.Credential{
		Token: contract.Token{
			ID:           "tok_" + pubID,
			IsMaster:     isMaster,
			TokenPreview: contract.MaskTokenPreview(value),
			Digest:       Digest(value),
			Grant:        g,
			CreatedAt:    time.Now().UTC(),
		},
		Secret: value,
	}
}

func Open(store TokenStore, cfg Bootstrap) (*Service, error) {
	masterRaw := strings.TrimSpace(cfg.MasterToken)
	if masterRaw == "" {
		masterRaw = strings.TrimSpace(cfg.BusinessToken)
	}
	var masterCred *contract.Credential
	var masterDigest string
	var masterGrant contract.Grant
	if masterRaw != "" {
		_ = masterGrant.NormalizeAndValidate(true, false)
		c := IssueCredential(masterGrant, true, masterRaw)
		masterCred = &c
		masterDigest = c.Digest
	}
	rows, groupRows, err := store.BootstrapAndLoad(context.Background(), masterCred, masterDigest, masterGrant)
	if err != nil {
		return nil, err
	}

	s := &Service{
		store:  store,
		active: map[string]contract.Token{},
		groups: map[string]sandbox.GroupInfo{},
		used:   map[string]time.Time{},
	}
	for _, grp := range groupRows {
		s.groups[grp.Name] = grp
	}
	if _, ok := s.groups[contract.DefaultGroup]; !ok {
		now := time.Now().UTC()
		s.groups[contract.DefaultGroup] = sandbox.GroupInfo{
			GroupSpec: sandbox.GroupSpec{Name: contract.DefaultGroup, NetworkMode: sandbox.GroupNetworkPublicOnly},
			BuiltIn:   true,
			CreatedAt: now,
			UpdatedAt: now,
		}
	}

	if roRaw := strings.TrimSpace(cfg.ReadOnlyToken); roRaw != "" {
		roGrant := contract.Grant{
			Label:  "env:readonly",
			Role:   sandbox.RoleGroupViewer,
			Groups: []string{contract.DomainWildcard},
		}
		if err := roGrant.NormalizeAndValidate(false, false); err != nil {
			return nil, err
		}
		roCred := IssueCredential(roGrant, false, roRaw)
		roCred.ID = "tok_env_readonly"
		s.readOnly = &roCred.Token
	}

	now := time.Now().UTC()
	for _, row := range rows {
		if !row.Active(now) {
			continue
		}
		if err := row.Grant.NormalizeAndValidate(row.IsMaster, false); err != nil {
			return nil, err
		}
		s.active[row.Digest] = row
	}
	s.publishSnapshotLocked()
	return s, nil
}

func (s *Service) publishSnapshotLocked() {
	now := time.Now().UTC()
	for digest, tok := range s.active {
		if !tok.Active(now) {
			delete(s.active, digest)
		}
	}
	s.snapshot.Store(buildAuthSnapshot(s.active, s.groups, s.readOnly))
}

func (s *Service) snap() *authSnapshot {
	if s == nil {
		return nil
	}
	return s.snapshot.Load()
}

// EnforceCap performs a lock-free (< 15 ns) bitmask + precompiled glob check against the atomic snapshot.
func (s *Service) EnforceCap(sub, dom string, required contract.CapMask) bool {
	snap := s.snap()
	if snap == nil || sub == "" {
		return false
	}
	ct := snap.byID[sub]
	if ct == nil || !ct.token.Active(time.Now().UTC()) {
		return false
	}
	return ct.allowsCap(dom, dom == contract.DomainSystem, required)
}

func (s *Service) Enforce(sub, dom, obj, act string) bool {
	sys, bit, ok := contract.ObjectActionBit(dom, obj, act)
	if !ok {
		return false
	}
	snap := s.snap()
	if snap == nil || sub == "" {
		return false
	}
	ct := snap.byID[sub]
	if ct == nil || !ct.token.Active(time.Now().UTC()) {
		return false
	}
	return ct.allowsCap(dom, sys, bit)
}

func (s *Service) LookupGroup(name string) (sandbox.GroupInfo, bool) {
	snap := s.snap()
	if snap == nil {
		return sandbox.GroupInfo{}, false
	}
	if name == "" {
		name = contract.DefaultGroup
	}
	grp, ok := snap.groups[name]
	return grp, ok
}

func (s *Service) LookupSpace(name string) (sandbox.SpaceSpec, bool) {
	if name == "" || name == contract.DefaultGroup {
		return sandbox.SpaceSpec{}, false
	}
	grp, ok := s.LookupGroup(name)
	return grp.GroupSpec, ok
}

func (s *Service) AllowedGroups(tok contract.Token) (all bool, groups []string) {
	if tok.IsSuperadmin() || slices.Contains(tok.Groups, contract.DomainWildcard) {
		return true, nil
	}
	snap := s.snap()
	if snap == nil {
		return false, tok.EffectiveGroups()
	}
	var out []string
	for _, existing := range snap.groupNames {
		if tok.AllowsGroup(existing) {
			out = append(out, existing)
		}
	}
	return false, out
}

// ResolveGroup determines the target group lock-free from the atomic snapshot,
// enforcing scope permissions (403) and explicit group existence (404 group_not_found).
func (s *Service) ResolveGroup(tok contract.Token, requested string) (sandbox.GroupInfo, error) {
	snap := s.snap()
	if snap == nil {
		return sandbox.GroupInfo{}, sandbox.Unauthorized("authentication unavailable")
	}
	requested = strings.TrimSpace(requested)
	target := requested
	if target == "" {
		switch {
		case tok.IsSuperadmin() || slices.Contains(tok.Groups, contract.DomainWildcard):
			target = contract.DefaultGroup
		case len(tok.Groups) == 1 && !contract.HasGlobMeta(tok.Groups[0]):
			target = tok.Groups[0]
		case len(tok.Groups) > 0:
			if tok.AllowsGroup(contract.DefaultGroup) {
				target = contract.DefaultGroup
			} else {
				for _, gName := range snap.groupNames {
					if tok.AllowsGroup(gName) {
						target = gName
						break
					}
				}
				if target == "" {
					target = tok.Groups[0]
				}
			}
		case tok.Name != "" && tok.Name != contract.DefaultGroup:
			target = tok.Name
		default:
			target = contract.DefaultGroup
		}
	} else if !sandbox.ValidNamespace(target) || target == contract.DomainSystem || target == "admin" {
		return sandbox.GroupInfo{}, sandbox.BadRequest("invalid group")
	}

	if !tok.AllowsGroup(target) {
		return sandbox.GroupInfo{}, sandbox.Forbidden("token cannot access group " + target)
	}
	grp, ok := snap.groups[target]
	if !ok {
		return sandbox.GroupInfo{}, contract.GroupNotFoundError(target)
	}
	return grp, nil
}

// Authenticate validates a bearer token in constant time using the lock-free atomic snapshot.
// Structured "rb_<8hex>_<secret>" tokens locate their compiled entry in O(1) by public ID.
func (s *Service) Authenticate(raw, purpose string) (contract.Token, error) {
	if raw == "" {
		return contract.Token{}, sandbox.Unauthorized("missing bearer token")
	}
	snap := s.snap()
	if snap == nil {
		return contract.Token{}, sandbox.Unauthorized("authentication unavailable")
	}
	gotDigest := sha256.Sum256([]byte(raw))

	if pubID, ok := contract.ParseStructuredToken(raw); ok {
		ct := snap.byID["tok_"+pubID]
		if ct == nil {
			// Fallback in case a grace-period rotated predecessor shared an older digest or custom ID.
			ct = snap.byDigest[gotDigest]
		}
		if ct == nil || !ct.constantTimeEqual(gotDigest) {
			if ct == nil {
				subtle.ConstantTimeCompare(gotDigest[:], dummyDigest[:])
			}
			return contract.Token{}, sandbox.Unauthorized("invalid or expired bearer token")
		}
		return s.authorizeCompiled(ct, purpose)
	}

	ct := snap.byDigest[gotDigest]
	if ct == nil || !ct.constantTimeEqual(gotDigest) {
		if ct == nil {
			subtle.ConstantTimeCompare(gotDigest[:], dummyDigest[:])
		}
		return contract.Token{}, sandbox.Unauthorized("invalid or expired bearer token")
	}
	return s.authorizeCompiled(ct, purpose)
}

func (s *Service) authorizeCompiled(ct *compiledToken, purpose string) (contract.Token, error) {
	now := time.Now().UTC()
	if ct == nil || !ct.token.Active(now) {
		return contract.Token{}, sandbox.Unauthorized("invalid or expired bearer token")
	}
	t := ct.token
	if !t.CanAccess(purpose) {
		return contract.Token{}, sandbox.Forbidden("token cannot access this service")
	}
	if purpose == contract.Admin && !t.IsSuperadmin() && !ct.groupMask.Has(contract.CapAdminAccess) {
		return contract.Token{}, sandbox.Forbidden("token does not have Admin access")
	}
	if t.ID != "tok_env_readonly" {
		s.usageMu.Lock()
		if now.After(s.used[t.ID]) {
			s.used[t.ID] = now
		}
		s.usageMu.Unlock()
	}
	return t, nil
}

func (s *Service) Resume(rawDigestHex, purpose string) (contract.Token, error) {
	snap := s.snap()
	if snap == nil {
		return contract.Token{}, sandbox.Unauthorized("authentication unavailable")
	}
	return s.authorizeCompiled(snap.byHex[rawDigestHex], purpose)
}

func (s *Service) ResumeByID(tokenID, purpose string) (contract.Token, error) {
	snap := s.snap()
	if snap == nil {
		return contract.Token{}, sandbox.Unauthorized("authentication unavailable")
	}
	return s.authorizeCompiled(snap.byID[tokenID], purpose)
}

func (s *Service) Flush() error {
	s.flushMu.Lock()
	defer s.flushMu.Unlock()
	s.usageMu.Lock()
	if len(s.used) == 0 {
		s.usageMu.Unlock()
		return nil
	}
	pending := s.used
	s.used = map[string]time.Time{}
	s.usageMu.Unlock()
	err := s.store.FlushLastUsed(pending)
	if err != nil {
		s.usageMu.Lock()
		for id, at := range pending {
			if at.After(s.used[id]) {
				s.used[id] = at
			}
		}
		s.usageMu.Unlock()
	}
	return err
}

// Groups CRUD

func (s *Service) ListGroups(ctx context.Context, actor contract.Token) ([]sandbox.GroupInfo, error) {
	if !actor.CanAccess(contract.Admin) {
		return nil, sandbox.Forbidden("Admin access required")
	}
	rows, err := s.store.ListGroups(ctx)
	if err != nil {
		return nil, err
	}
	idCounts, _ := s.store.GroupCounts(ctx)

	now := time.Now().UTC()
	tokCounts := map[string]int{}
	if snap := s.snap(); snap != nil {
		for _, ct := range snap.byHex {
			t := ct.token
			if !t.Active(now) || t.IsSuperadmin() || t.ID == "tok_env_readonly" {
				continue
			}
			for _, gRow := range rows {
				if ct.groups.matches(gRow.Name) {
					tokCounts[gRow.Name]++
				}
			}
		}
	}

	out := make([]sandbox.GroupInfo, 0, len(rows))
	for _, grp := range rows {
		if !actor.IsSuperadmin() && !s.EnforceCap(actor.ID, grp.Name, contract.CapGroupsRead) {
			continue
		}
		grp.TotalIdentities = idCounts[grp.Name]
		grp.ActiveTokens = tokCounts[grp.Name]
		out = append(out, grp)
	}
	return out, nil
}

func (s *Service) GetGroup(ctx context.Context, actor contract.Token, name string) (sandbox.GroupInfo, error) {
	name = strings.TrimSpace(name)
	if !sandbox.ValidNamespace(name) {
		return sandbox.GroupInfo{}, sandbox.BadRequest("invalid group name")
	}
	if !actor.IsSuperadmin() && !s.EnforceCap(actor.ID, name, contract.CapGroupsRead) {
		return sandbox.GroupInfo{}, sandbox.Forbidden("cannot view this group")
	}
	groups, err := s.ListGroups(ctx, actor)
	if err != nil {
		return sandbox.GroupInfo{}, err
	}
	for _, grp := range groups {
		if grp.Name == name {
			return grp, nil
		}
	}
	return sandbox.GroupInfo{}, contract.GroupNotFoundError(name)
}

func (s *Service) CreateGroup(ctx context.Context, actor contract.Token, requestID string, spec sandbox.GroupSpec) (sandbox.GroupInfo, error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	if !s.EnforceCap(actor.ID, contract.DomainSystem, contract.CapSystemGroupsManage) {
		return sandbox.GroupInfo{}, sandbox.Forbidden("superadmin required to create groups")
	}
	created, err := s.store.CreateGroup(ctx, actor.ID, requestID, spec)
	if err != nil {
		return sandbox.GroupInfo{}, err
	}
	nextGroups := maps.Clone(s.groups)
	nextGroups[created.Name] = created
	s.groups = nextGroups
	s.publishSnapshotLocked()
	return created, nil
}

func (s *Service) UpdateGroup(ctx context.Context, actor contract.Token, requestID, name string, patch sandbox.GroupPatch) (sandbox.GroupInfo, error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	if !s.EnforceCap(actor.ID, contract.DomainSystem, contract.CapSystemGroupsManage) {
		return sandbox.GroupInfo{}, sandbox.Forbidden("superadmin required to update group configuration")
	}
	updated, err := s.store.UpdateGroup(ctx, actor.ID, requestID, name, patch)
	if err != nil {
		return sandbox.GroupInfo{}, err
	}
	nextGroups := maps.Clone(s.groups)
	nextGroups[updated.Name] = updated
	s.groups = nextGroups
	for k, tok := range s.active {
		if !tok.IsSuperadmin() && len(tok.EffectiveGroups()) == 1 && tok.EffectiveGroups()[0] == updated.Name {
			tok.SpaceSpec = updated.GroupSpec
			s.active[k] = tok
		}
	}
	s.publishSnapshotLocked()
	return updated, nil
}

func (s *Service) DeleteGroup(ctx context.Context, actor contract.Token, requestID, name string) error {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	if !s.EnforceCap(actor.ID, contract.DomainSystem, contract.CapSystemGroupsManage) {
		return sandbox.Forbidden("superadmin required to delete groups")
	}
	if s.beginGroupDelete != nil {
		release, err := s.beginGroupDelete(strings.TrimSpace(name))
		if err != nil {
			return err
		}
		defer release()
	}
	if err := s.store.DeleteGroup(ctx, actor.ID, requestID, name); err != nil {
		return err
	}
	rows, err := s.store.ListAll(ctx)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	nextGroups := maps.Clone(s.groups)
	delete(nextGroups, strings.TrimSpace(name))
	s.groups = nextGroups
	nextActive := make(map[string]contract.Token, len(rows))
	for _, r := range rows {
		if !r.Active(now) {
			continue
		}
		_ = r.Grant.NormalizeAndValidate(r.IsMaster, false)
		nextActive[r.Digest] = r
	}
	s.active = nextActive
	s.publishSnapshotLocked()
	return nil
}

// Tokens CRUD & Grace-Period Rotation

func (s *Service) List(ctx context.Context, actor contract.Token) ([]contract.Token, error) {
	if !actor.CanAccess(contract.Admin) || !actor.Has(contract.TokensRead) {
		return nil, sandbox.Forbidden("tokens.read required")
	}
	if err := s.Flush(); err != nil {
		return nil, err
	}
	rows, err := s.store.ListAll(ctx)
	if err != nil {
		return nil, err
	}
	visible := make([]contract.Token, 0, len(rows)+1)
	if s.readOnly != nil && actor.IsSuperadmin() {
		visible = append(visible, *s.readOnly)
	}
	for _, t := range rows {
		_ = t.Grant.NormalizeAndValidate(t.IsMaster, false)
		if actor.IsSuperadmin() || (!t.IsSuperadmin() && actor.Covers(t.Grant)) {
			visible = append(visible, t)
		}
	}
	return visible, nil
}

func (s *Service) Create(ctx context.Context, actor contract.Token, requestID string, g contract.Grant) (contract.Credential, error) {
	legacySpaceCreate := strings.TrimSpace(g.Role) == "" && strings.TrimSpace(g.Name) != ""
	if err := g.NormalizeAndValidate(false, true); err != nil {
		return contract.Credential{}, err
	}
	return s.change(ctx, actor, requestID, "token.create", "", g, legacySpaceCreate, 0)
}

func (s *Service) UpdateSpace(ctx context.Context, actor contract.Token, requestID, idOrName string, patch sandbox.SpacePatch) (contract.Token, error) {
	return s.UpdateToken(ctx, actor, requestID, idOrName, sandbox.TokenPatch{SpacePatch: patch})
}

func (s *Service) liveActorLocked(actor contract.Token) (contract.Token, bool) {
	if snap := s.snap(); snap != nil {
		if ct := snap.byID[actor.ID]; ct != nil {
			return ct.token, ct.token.Active(time.Now().UTC())
		}
		if actor.Digest != "" {
			if ct := snap.byHex[actor.Digest]; ct != nil {
				return ct.token, ct.token.Active(time.Now().UTC())
			}
		}
	}
	return contract.Token{}, false
}

func (s *Service) UpdateToken(ctx context.Context, actor contract.Token, requestID, idOrName string, patch sandbox.TokenPatch) (contract.Token, error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()

	liveActor, ok := s.liveActorLocked(actor)
	if !ok {
		return contract.Token{}, sandbox.Unauthorized("invalid administrator")
	}
	row, updatedGroup, err := s.store.UpdateToken(ctx, liveActor, requestID, idOrName, patch)
	if err != nil {
		return contract.Token{}, err
	}
	if updatedGroup != nil {
		nextGroups := maps.Clone(s.groups)
		nextGroups[updatedGroup.Name] = *updatedGroup
		s.groups = nextGroups
	}
	s.active[row.Digest] = row
	s.publishSnapshotLocked()
	return row, nil
}

func (s *Service) Rotate(ctx context.Context, actor contract.Token, requestID, idOrName string) (contract.Credential, error) {
	return s.RotateWithGrace(ctx, actor, requestID, idOrName, 0)
}

func (s *Service) RotateWithGrace(ctx context.Context, actor contract.Token, requestID, idOrName string, graceSeconds int) (contract.Credential, error) {
	if graceSeconds < 0 || graceSeconds > 7*86400 {
		return contract.Credential{}, sandbox.BadRequest("grace_seconds must be between 0 and 604800")
	}
	return s.change(ctx, actor, requestID, "token.rotate", idOrName, contract.Grant{}, false, graceSeconds)
}

func (s *Service) Revoke(ctx context.Context, actor contract.Token, requestID, idOrName string) error {
	_, err := s.change(ctx, actor, requestID, "token.revoke", idOrName, contract.Grant{}, false, 0)
	return err
}

func (s *Service) ActiveRevokedIDs(ctx context.Context, since time.Time) ([]string, error) {
	return s.store.ActiveRevokedIDs(ctx, since)
}

func (s *Service) IsTokenActive(ctx context.Context, tokenID string) (bool, error) {
	if snap := s.snap(); snap != nil {
		if ct := snap.byID[tokenID]; ct != nil {
			return ct.token.Active(time.Now().UTC()), nil
		}
	}
	return s.store.IsTokenActive(ctx, tokenID)
}

func (s *Service) change(
	ctx context.Context,
	actor contract.Token,
	requestID, action, idOrName string,
	g contract.Grant,
	legacySpaceCreate bool,
	graceSeconds int,
) (contract.Credential, error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	liveActor, ok := s.liveActorLocked(actor)
	if !ok {
		return contract.Credential{}, sandbox.Unauthorized("invalid administrator")
	}
	old, next, upsertedGroup, err := s.store.ChangeToken(
		ctx,
		liveActor,
		requestID,
		action,
		idOrName,
		g,
		legacySpaceCreate,
		graceSeconds,
		func(gr contract.Grant, master bool) contract.Credential {
			return IssueCredential(gr, master, "")
		},
	)
	if err != nil {
		return contract.Credential{}, err
	}
	if upsertedGroup != nil {
		nextGroups := maps.Clone(s.groups)
		nextGroups[upsertedGroup.Name] = *upsertedGroup
		s.groups = nextGroups
	}
	if old.ID != "" {
		if action == "token.rotate" && graceSeconds > 0 && old.GraceUntil != nil && old.GraceUntil.After(time.Now().UTC()) {
			s.active[old.Digest] = old
		} else {
			delete(s.active, old.Digest)
		}
	}
	if next.ID != "" {
		s.active[next.Digest] = next.Token
	}
	s.publishSnapshotLocked()
	return next, nil
}

func (s *Service) SetGroupDeletionCheck(begin func(string) (func(), error)) {
	s.beginGroupDelete = begin
}
