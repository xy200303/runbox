package auth

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/xy200303/runbox/internal/audit"
	"github.com/xy200303/runbox/sdk/go"
)

type Bootstrap struct {
	BusinessToken, AdminToken string
	AdminEnabled              bool
	StateDir                  string
}

// Service keeps active credentials in memory. A change is visible only after
// both the token and the audit entry commit. Revoked rows remain as tombstones.
type Service struct {
	mu        sync.RWMutex // protects published credentials, never held across I/O
	mutations sync.Mutex   // orders management changes and recovery only
	usageMu   sync.Mutex
	flushMu   sync.Mutex
	db        *gorm.DB
	active    map[string]Token
	used      map[string]time.Time
}

func Open(db *gorm.DB, cfg Bootstrap) (*Service, error) {
	if err := db.AutoMigrate(&Token{}, &audit.Event{}); err != nil {
		return nil, err
	}
	s := &Service{db: db, active: map[string]Token{}, used: map[string]time.Time{}}
	var generated bool
	err := db.Transaction(func(tx *gorm.DB) error {
		for _, purpose := range []string{Business, Admin} {
			if purpose == Admin && !cfg.AdminEnabled {
				continue
			}
			var count int64
			if err := tx.Model(&Token{}).Where("purpose = ?", purpose).Count(&count).Error; err != nil {
				return err
			}
			if count != 0 {
				continue
			}
			raw := cfg.BusinessToken
			if purpose == Admin {
				raw = cfg.AdminToken
			} else if raw == "" {
				continue
			}
			cred := issue(Grant{Purpose: purpose, Permissions: permissions[purpose]}, raw)
			if err := tx.Create(&cred.Token).Error; err != nil {
				return fmt.Errorf("initialize %s token: %w", purpose, err)
			}
			if err := audit.Record(tx, audit.Event{Actor: "local", Action: "token.bootstrap", Target: cred.ID}); err != nil {
				return err
			}
			if purpose == Admin && raw == "" {
				if err := saveBootstrap(cfg.StateDir, cred.Secret); err != nil {
					return err
				}
				generated = true
			}
		}
		var rows []Token
		if err := tx.Where("revoked_at IS NULL").Find(&rows).Error; err != nil {
			return err
		}
		now := time.Now()
		for _, row := range rows {
			if !row.Active(now) {
				continue
			}
			if err := row.Grant.validate(); err != nil {
				return fmt.Errorf("invalid stored grant %s: %w", row.ID, err)
			}
			s.active[row.Digest] = row
		}
		return nil
	})
	if err != nil {
		if generated {
			discardBootstrap(cfg.StateDir)
		}
		return nil, err
	}
	return s, nil
}

func (s *Service) Authenticate(raw, purpose string) (Token, error) {
	if raw == "" {
		return Token{}, sandbox.Unauthorized("missing bearer token")
	}
	return s.Resume(digest(raw), purpose)
}

// Resume rechecks the parent grant of a server-side session on every use.
// Only server-owned state may supply key. It is never read from the client.
func (s *Service) Resume(key, purpose string) (Token, error) {
	now := time.Now().UTC()
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.active[key]
	if !ok || !t.Active(now) {
		return Token{}, sandbox.Unauthorized("invalid or expired bearer token")
	}
	if t.Purpose != purpose {
		return Token{}, sandbox.Forbidden("token cannot access this service")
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
	err := s.db.Transaction(func(tx *gorm.DB) error {
		for id, at := range pending {
			if err := tx.Model(&Token{}).Where("id = ?", id).Update("last_used_at", at).Error; err != nil {
				return err
			}
		}
		return nil
	})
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

func (s *Service) List(ctx context.Context, actor Token) ([]Token, error) {
	if actor.Purpose != Admin || !actor.Has(TokensRead) {
		return nil, sandbox.Forbidden("tokens.read required")
	}
	if err := s.Flush(); err != nil {
		return nil, err
	}
	var rows []Token
	if err := s.db.WithContext(ctx).Order("created_at DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	visible := make([]Token, 0, len(rows))
	for _, t := range rows {
		if actor.covers(t.Grant) {
			visible = append(visible, t)
		}
	}
	return visible, nil
}

func (s *Service) Audit(ctx context.Context, actor Token) ([]audit.Event, error) {
	if actor.Purpose != Admin || !actor.Has(AuditRead) {
		return nil, sandbox.Forbidden("audit.read required")
	}
	events := []audit.Event{}
	var before uint64
	for len(events) < 100 {
		var page []audit.Event
		q := s.db.WithContext(ctx).Order("id DESC").Limit(100)
		if before != 0 {
			q = q.Where("id < ?", before)
		}
		if err := q.Find(&page).Error; err != nil {
			return nil, err
		}
		for _, e := range page {
			if actor.covers(Grant{Namespaces: e.Namespaces}) {
				events = append(events, e)
			}
			if len(events) == 100 {
				break
			}
		}
		if len(page) < 100 {
			break
		}
		before = page[len(page)-1].ID
	}
	return events, nil
}

func (s *Service) Create(ctx context.Context, actor Token, requestID string, g Grant) (Credential, error) {
	if err := g.validate(); err != nil {
		return Credential{}, err
	}
	return s.change(ctx, actor, requestID, "token.create", "", g)
}

func (s *Service) Rotate(ctx context.Context, actor Token, requestID, id string) (Credential, error) {
	return s.change(ctx, actor, requestID, "token.rotate", id, Grant{})
}

func (s *Service) Revoke(ctx context.Context, actor Token, requestID, id string) error {
	_, err := s.change(ctx, actor, requestID, "token.revoke", id, Grant{})
	return err
}

func (s *Service) change(ctx context.Context, actor Token, requestID, action, id string, g Grant) (Credential, error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	s.mu.RLock()
	actor, ok := s.active[actor.Digest]
	s.mu.RUnlock()
	now := time.Now().UTC()
	if !ok || !actor.Active(now) {
		return Credential{}, sandbox.Unauthorized("invalid administrator")
	}
	var old Token
	var next Credential
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if action != "token.create" {
			err := tx.Where("id = ? AND revoked_at IS NULL", id).First(&old).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return sandbox.NotFound("token not found")
			}
			if err != nil {
				return err
			}
			g = old.Grant
			if !actor.covers(g) {
				return sandbox.NotFound("token not found")
			}
			if action == "token.rotate" && !old.Active(now) {
				return sandbox.BadRequest("cannot rotate an expired token")
			}
		}
		if !actor.mayManage(g) {
			return sandbox.Forbidden("cannot manage this grant")
		}
		e := audit.Event{Actor: actor.ID, RequestID: requestID, Action: action, Target: id, Namespaces: g.Namespaces}
		if old.ID != "" {
			q := tx.Model(&Token{}).Where("id = ? AND revoked_at IS NULL", id).Update("revoked_at", now)
			if q.Error != nil {
				return q.Error
			}
			if q.RowsAffected != 1 {
				return sandbox.NotFound("token not found")
			}
		}
		if action != "token.revoke" {
			next = issue(g, "")
			if err := tx.Create(&next.Token).Error; err != nil {
				return err
			}
			if old.ID == "" {
				e.Target = next.ID
			} else {
				e.Replacement = next.ID
			}
		}
		return audit.Record(tx, e)
	})
	if err != nil {
		return Credential{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old.ID != "" {
		delete(s.active, old.Digest)
	}
	if next.ID != "" {
		s.active[next.Digest] = next.Token
	}
	return next, nil
}
