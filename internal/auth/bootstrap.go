package auth

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"gorm.io/gorm"

	"github.com/xy200303/runbox/internal/audit"
)

const bootstrapName = "admin.bootstrap"
const claimLifetime = 10 * time.Minute

func saveBootstrap(state, secret string) error {
	if state == "" {
		return errors.New("private state directory required")
	}
	f, err := os.OpenFile(filepath.Join(state, bootstrapName), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(secret)
	if err = errors.Join(err, f.Close()); err != nil {
		discardBootstrap(state)
	}
	return err
}

func discardBootstrap(state string) {
	_ = os.Remove(filepath.Join(state, bootstrapName))
}

func ExpireBootstrap(state string) {
	info, err := os.Lstat(filepath.Join(state, bootstrapName))
	if err == nil && time.Since(info.ModTime()) >= claimLifetime {
		discardBootstrap(state)
	}
}

// Claim is serialized with rotation and reset. The secret is removed before
// being returned and never transmitted on a network listener.
func (s *Service) Claim(state string) (string, error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	ExpireBootstrap(state)
	path := filepath.Join(state, bootstrapName)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", errors.New("no pending bootstrap credential")
	}
	if err = os.Remove(path); err != nil {
		return "", err
	}
	s.mu.RLock()
	t := s.active[digest(string(data))]
	s.mu.RUnlock()
	if t.Purpose != Admin || !t.Active(time.Now()) {
		return "", errors.New("bootstrap credential is no longer active")
	}
	if err = s.db.Create(&audit.Event{Actor: "local", Action: "token.claim", Target: t.ID}).Error; err != nil {
		return "", err
	}
	return string(data), nil
}

// Reset is reachable only through the local privileged control socket.
func (s *Service) Reset(state string) (string, error) {
	s.mutations.Lock()
	defer s.mutations.Unlock()
	next := issue(Grant{Purpose: Admin, Permissions: permissions[Admin]}, "")
	err := s.db.Transaction(func(tx *gorm.DB) error {
		q := tx.Model(&Token{}).Where("purpose = ? AND revoked_at IS NULL", Admin).Update("revoked_at", time.Now().UTC())
		if q.Error != nil {
			return q.Error
		}
		if err := tx.Create(&next.Token).Error; err != nil {
			return err
		}
		return audit.Record(tx, audit.Event{Actor: "local", Action: "token.reset", Target: next.ID})
	})
	if err != nil {
		return "", fmt.Errorf("reset: %w", err)
	}
	discardBootstrap(state)
	s.mu.Lock()
	defer s.mu.Unlock()
	for digest, t := range s.active {
		if t.Purpose == Admin {
			delete(s.active, digest)
		}
	}
	s.active[next.Digest] = next.Token
	return next.Secret, nil
}
