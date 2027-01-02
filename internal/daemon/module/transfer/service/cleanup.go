package service

import (
	"context"
	"os"
	"time"

	"github.com/xy200303/runbox/internal/executor/proc"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func (s *Service) cleanup(ctx context.Context, key string) error {
	if s.moving(key) {
		return migrationBusy()
	}
	return s.removeWorkspace(key)
}

func (s *Service) removeWorkspace(key string) error {
	dir := s.workspacePath(key)
	s.files.Drop(dir)
	s.roots.Delete(key)
	return s.identities.Release(key, func(uid int) error {
		if proc.CanDropPrivileges() {
			if err := proc.ReapUID(uid); err != nil {
				return err
			}
		}
		return os.RemoveAll(dir)
	})
}

func (s *Service) PreviewCleanup(seconds int) sandbox.CleanupPreview {
	result := sandbox.CleanupPreview{RetentionSeconds: seconds}
	if s.identities == nil {
		return result
	}
	cutoff := time.Now().Add(-time.Duration(seconds) * time.Second)
	for _, key := range s.identities.IdleBefore(cutoff) {
		if s.moving(key) {
			result.Active++
			continue
		}
		end, ok := s.exec.BeginRemoval(context.Background(), key, false)
		if !ok {
			result.Active++
			continue
		}
		end(false)
		if seen := s.identities.LastSeen(key); !seen.IsZero() && seen.Before(cutoff) {
			result.Eligible++
		}
	}
	return result
}

func (s *Service) Sweep(ctx context.Context) (int, error) {
	now := time.Now()
	if s.identities == nil {
		return 0, nil
	}
	defaultRetention := s.opts.Retention
	if s.admission != nil {
		if seconds := s.admission.Snapshot().RetentionSeconds; seconds > 0 {
			defaultRetention = time.Duration(seconds) * time.Second
		}
	}
	swept := 0
	for _, key := range s.identities.IdleBefore(now) {
		if err := ctx.Err(); err != nil {
			return swept, err
		}
		retention := defaultRetention
		grp := s.identities.LookupGroup(key)
		ns := s.identities.LookupNamespace(key)
		if sp, ok := s.ResolveSpaceSpec(ctx, grp, ns); ok && sp.RetentionSeconds > 0 {
			retention = time.Duration(sp.RetentionSeconds) * time.Second
		}
		cutoff := now.Add(-retention)
		seen := s.identities.LastSeen(key)
		if seen.IsZero() || !seen.Before(cutoff) {
			continue
		}
		if s.moving(key) {
			continue
		}
		end, ok := s.exec.BeginRemoval(ctx, key, false)
		if !ok {
			continue
		}
		removed := false
		if seen := s.identities.LastSeen(key); !seen.IsZero() && seen.Before(cutoff) {
			if err := s.cleanup(ctx, key); err != nil {
				s.log.Warn("workspace cleanup failed", "key", key, "error", err)
			} else {
				removed = true
				swept++
				s.log.Info("workspace expired", "key", key, "idle", now.Sub(seen).String())
			}
		}
		end(removed)
	}
	return swept, nil
}

func (s *Service) Fence() {
	if s.admission != nil {
		s.admission.Close()
	}
	if s.exec != nil {
		_ = s.exec.Close()
	}
	if s.files != nil {
		s.files.Close()
	}
	s.roots.Range(func(key, value any) bool {
		var uid int
		var ok bool
		if s.identities != nil {
			uid, ok = s.identities.Lookup(key.(string))
		} else if entry, valid := value.(*workspaceRoot); valid && entry.uid > 0 {
			uid, ok = entry.uid, true
		}
		if ok && proc.CanDropPrivileges() {
			if err := proc.ReapUID(uid); err != nil {
				s.log.Error("worker fencing failed", "error", err)
			}
		}
		return true
	})
}

// Presigned single-use transfer grants
