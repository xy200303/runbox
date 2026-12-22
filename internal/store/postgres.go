package store

import (
	"context"
	"errors"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// OpenPostgres connects without creating a schema. The role that owns the
// database checks its binding before applying migrations.
func OpenPostgres(dsn string) (*Store, error) {
	if dsn == "" {
		return nil, errors.New("PostgreSQL DSN required")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, errors.New("invalid PostgreSQL connection settings")
	}
	pool, err := db.DB()
	if err != nil {
		return nil, errors.New("cannot open PostgreSQL pool")
	}
	pool.SetMaxOpenConns(24)
	pool.SetMaxIdleConns(6)
	pool.SetConnMaxIdleTime(5 * time.Minute)
	pool.SetConnMaxLifetime(time.Hour)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := pool.PingContext(ctx); err != nil {
		_ = pool.Close()
		return nil, errors.New("PostgreSQL unavailable, check RUNBOX_DB_DSN")
	}
	return &Store{db: db}, nil
}

func (s *Store) Ping(ctx context.Context) error {
	pool, err := s.db.DB()
	if err != nil || pool.PingContext(ctx) != nil {
		return errors.New("state database unavailable")
	}
	return nil
}

// Never treat a controller schema or a database previously assigned to a
// different data volume as a new standalone deployment.
func (s *Store) checkVolume(fresh bool, id string) error {
	if fresh {
		var used bool
		err := s.db.Raw("SELECT to_regclass('volume_bindings') IS NOT NULL OR to_regclass('identities') IS NOT NULL OR to_regclass('tokens') IS NOT NULL OR to_regclass('clusters') IS NOT NULL").Scan(&used).Error
		if err != nil || used {
			return errors.New("PostgreSQL database is not available for a fresh volume")
		}
		return nil
	}
	var binding volumeBinding
	if err := s.db.Where("slot = ?", 1).First(&binding).Error; err != nil || binding.VolumeID != id {
		return errors.New("state database does not match this volume")
	}
	return nil
}
