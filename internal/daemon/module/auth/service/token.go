package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"time"

	"github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type Bootstrap struct {
	MasterToken   string
	BusinessToken string
}

// TokenStore defines atomic persistence operations implemented by auth/model.
type TokenStore interface {
	BootstrapAndLoad(ctx context.Context, masterCred *contract.Credential, masterRawDigest string, masterGrant contract.Grant) ([]contract.Token, error)
	FlushLastUsed(pending map[string]time.Time) error
	ListAll(ctx context.Context) ([]contract.Token, error)
	UpdateSpace(ctx context.Context, actor contract.Token, requestID, idOrName string, patch sandbox.SpacePatch) (contract.Token, error)
	ChangeToken(ctx context.Context, actor contract.Token, requestID, action, idOrName string, g contract.Grant, issueFn func(contract.Grant, bool) contract.Credential) (old contract.Token, next contract.Credential, err error)
	ActiveRevokedIDs(ctx context.Context, since time.Time) ([]string, error)
	IsTokenActive(ctx context.Context, tokenID string) (bool, error)
}

type Service struct {
	mu        sync.RWMutex
	mutations sync.Mutex
	usageMu   sync.Mutex
	flushMu   sync.Mutex
	store     TokenStore
	active    map[string]contract.Token
	spaces    map[string]sandbox.SpaceSpec
	used      map[string]time.Time
}

func Digest(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func secretPrefixTag(spaceName string) string {
	if spaceName == "" || spaceName == "default" {
		return "rb_"
	}
	var b strings.Builder
	b.WriteString("rb_")
	for _, r := range strings.ToLower(spaceName) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
		if b.Len() >= 19 {
			break
		}
	}
	if b.Len() == 3 {
		return "rb_"
	}
	b.WriteByte('_')
	return b.String()
}

func IssueCredential(g contract.Grant, isMaster bool, value string) contract.Credential {
	if value == "" {
		value = secretPrefixTag(g.Name) + rand.Text() + rand.Text()
	}
	return contract.Credential{
		Token: contract.Token{
			ID:        "tok_" + rand.Text(),
			IsMaster:  isMaster,
			Digest:    Digest(value),
			Grant:     g,
			CreatedAt: time.Now().UTC(),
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
	rows, err := store.BootstrapAndLoad(context.Background(), masterCred, masterDigest, masterGrant)
	if err != nil {
		return nil, err
	}
	s := &Service{
		store:  store,
		active: map[string]contract.Token{},
		spaces: map[string]sandbox.SpaceSpec{},
		used:   map[string]time.Time{},
	}
	now := time.Now()
	for _, row := range rows {
		if !row.Active(now) {
			continue
		}
		if err := row.Grant.NormalizeAndValidate(row.IsMaster, false); err != nil {
			return nil, err
		}
		s.active[row.Digest] = row
		if !row.IsMaster && row.Name != "" {
			s.spaces[row.Name] = row.SpaceSpec
		}
	}
	return s, nil
}

func (s *Service) LookupSpace(name string) (sandbox.SpaceSpec, bool) {
	if s == nil || name == "" || name == "default" {
		return sandbox.SpaceSpec{}, false
	}
	s.mu.RLock()
	sp, ok := s.spaces[name]
	s.mu.RUnlock()
	return sp, ok
}

func (s *Service) Authenticate(raw, purpose string) (contract.Token, error) {
	if raw == "" {
		return contract.Token{}, sandbox.Unauthorized("missing bearer token")
	}
	return s.Resume(Digest(raw), purpose)
}

func (s *Service) Resume(key, purpose string) (contract.Token, error) {
	now := time.Now().UTC()
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.active[key]
	if !ok || !t.Active(now) {
		return contract.Token{}, sandbox.Unauthorized("invalid or expired bearer token")
	}
	if !t.CanAccess(purpose) {
		return contract.Token{}, sandbox.Forbidden("token cannot access this service")
	}
	s.usageMu.Lock()
	if now.After(s.used[t.ID]) {
		s.used[t.ID] = now
	}
	s.usageMu.Unlock()
	return t, nil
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
	visible := make([]contract.Token, 0, len(rows))
	for _, t := range rows {
		_ = t.Grant.NormalizeAndValidate(t.IsMaster, false)
		if actor.IsMaster || actor.Covers(t.Grant) {
			visible = append(visible, t)
		}
	}
	return visible, nil
}

func (s *Service) Create(ctx context.Context, actor contract.Token, requestID string, g contract.Grant) (contract.Credential, error) {
	if err := g.NormalizeAndValidate(false, true); err != nil {
		return contract.Credential{}, err
	}
	return s.change(ctx, actor, requestID, "token.create", "", g)
}

func (s *Service) UpdateSpace(ctx context.Context, actor contract.Token, requestID, idOrName string, patch sandbox.SpacePatch) (contract.Token, error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()

	s.mu.RLock()
	liveActor, ok := s.active[actor.Digest]
	s.mu.RUnlock()
	if !ok || !liveActor.Active(time.Now().UTC()) {
		return contract.Token{}, sandbox.Unauthorized("invalid administrator")
	}
	row, err := s.store.UpdateSpace(ctx, liveActor, requestID, idOrName, patch)
	if err != nil {
		return contract.Token{}, err
	}
	s.mu.Lock()
	s.active[row.Digest] = row
	if row.Name != "" {
		s.spaces[row.Name] = row.SpaceSpec
	}
	s.mu.Unlock()
	return row, nil
}

func (s *Service) Rotate(ctx context.Context, actor contract.Token, requestID, idOrName string) (contract.Credential, error) {
	return s.change(ctx, actor, requestID, "token.rotate", idOrName, contract.Grant{})
}

func (s *Service) Revoke(ctx context.Context, actor contract.Token, requestID, idOrName string) error {
	_, err := s.change(ctx, actor, requestID, "token.revoke", idOrName, contract.Grant{})
	return err
}

func (s *Service) ActiveRevokedIDs(ctx context.Context, since time.Time) ([]string, error) {
	return s.store.ActiveRevokedIDs(ctx, since)
}

func (s *Service) IsTokenActive(ctx context.Context, tokenID string) (bool, error) {
	return s.store.IsTokenActive(ctx, tokenID)
}

func (s *Service) change(ctx context.Context, actor contract.Token, requestID, action, idOrName string, g contract.Grant) (contract.Credential, error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	s.mu.RLock()
	liveActor, ok := s.active[actor.Digest]
	s.mu.RUnlock()
	if !ok || !liveActor.Active(time.Now().UTC()) {
		return contract.Credential{}, sandbox.Unauthorized("invalid administrator")
	}
	old, next, err := s.store.ChangeToken(ctx, liveActor, requestID, action, idOrName, g, func(gr contract.Grant, master bool) contract.Credential {
		return IssueCredential(gr, master, "")
	})
	if err != nil {
		return contract.Credential{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old.ID != "" {
		delete(s.active, old.Digest)
		if !old.IsMaster && old.Name != "" {
			delete(s.spaces, old.Name)
		}
	}
	if next.ID != "" {
		s.active[next.Digest] = next.Token
		if !next.IsMaster && next.Name != "" {
			s.spaces[next.Name] = next.SpaceSpec
		}
	}
	return next, nil
}
