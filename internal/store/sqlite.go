// Package store persists identity metadata and UID assignments.
package store

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Store owns the SQL connection pool and optional local volume lock.
type Store struct {
	db        *gorm.DB
	lock      *os.File
	volumeID  string
	closeOnce sync.Once
	closeErr  error
}

// Open creates or opens the database at path and applies the schema.
func Open(path string) (*Store, error) {
	return openSQLite(path, "")
}

func openSQLite(path, expectedVolume string) (*Store, error) {
	if path == "" {
		return nil, fmt.Errorf("store path is required")
	}
	db, err := gorm.Open(sqlite.Open(filepath.ToSlash(path)), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("sqlite handle: %w", err)
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	if expectedVolume != "" {
		var binding volumeBinding
		if err := db.Where("slot = ?", 1).First(&binding).Error; err != nil || binding.VolumeID != expectedVolume {
			_ = sqlDB.Close()
			return nil, fmt.Errorf("state database does not match this volume")
		}
	}
	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA synchronous=NORMAL",
		"PRAGMA busy_timeout=5000",
		"PRAGMA foreign_keys=ON",
	} {
		if err := db.Exec(pragma).Error; err != nil {
			sqlDB.Close()
			return nil, fmt.Errorf("%s: %w", pragma, err)
		}
	}
	if err := db.AutoMigrate(&Identity{}, &volumeBinding{}); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	// The identity table lists every tenant, so the database and its WAL files
	// must stay root-only even when the state directory permissions drift.
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if chmodErr := os.Chmod(path+suffix, 0o600); chmodErr != nil && !os.IsNotExist(chmodErr) {
			sqlDB.Close()
			return nil, fmt.Errorf("chmod %s: %w", path+suffix, chmodErr)
		}
	}
	return &Store{db: db}, nil
}

// DB is shared by the domain repositories wired together at startup.
func (s *Store) DB() *gorm.DB { return s.db }

// Close closes the underlying database.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	s.closeOnce.Do(func() {
		if s.lock != nil {
			defer s.lock.Close()
		}
		sqlDB, err := s.db.DB()
		if err != nil {
			s.closeErr = err
			return
		}
		s.closeErr = sqlDB.Close()
	})
	return s.closeErr
}
