package database

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const volumeFormat = "runbox-v0.4/"

type volumeBinding struct {
	Slot     int    `gorm:"primaryKey;autoIncrement:false"`
	VolumeID string `gorm:"size:32;not null"`
}

func OpenVolume(root string) (*Store, error) {
	return OpenBackend(root, "sqlite", "")
}

func OpenBackend(root, driver, dsn string) (*Store, error) {
	var external *Store
	retained := false
	switch driver {
	case "sqlite":
		if dsn != "" {
			return nil, errors.New("SQLite state is stored on the workspace volume")
		}
	case "postgres":
		var err error
		external, err = OpenPostgres(dsn)
		if err != nil {
			return nil, err
		}
		defer func() {
			if !retained {
				_ = external.Close()
			}
		}()
	default:
		return nil, errors.New("unsupported state database")
	}
	if err := os.MkdirAll(root, 0755); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		return nil, errors.New("invalid data root")
	}
	marker := filepath.Join(root, ".runbox-volume")
	state := filepath.Join(root, "state")
	work := filepath.Join(root, "workspaces")
	dbPath := filepath.Join(state, "runbox.db")
	info, err := os.Lstat(marker)
	fresh := os.IsNotExist(err)
	flags := os.O_RDWR
	if fresh {
		for _, dir := range []string{state, work, filepath.Join(root, "spaces")} {
			if !isEmptyOrMissingDir(dir) {
				return nil, errors.New("unrecognized data volume: use a fresh root or restore its original marker")
			}
		}
		if external != nil {
			if err := external.checkVolume(true, ""); err != nil {
				return nil, err
			}
		}
		flags |= os.O_CREATE | os.O_EXCL
	} else if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("invalid volume marker")
	}
	lock, err := os.OpenFile(marker, flags, 0600)
	if err != nil {
		return nil, err
	}
	defer func() {
		if !retained {
			_ = lock.Close()
		}
	}()
	if err := lockVolume(lock); err != nil {
		return nil, fmt.Errorf("cannot obtain exclusive volume lock: %w", err)
	}
	var id string
	if fresh {
		var key [16]byte
		rand.Read(key[:])
		id = hex.EncodeToString(key[:])
		if _, err = lock.WriteString(volumeFormat + id); err != nil {
			return nil, err
		}
		if err = lock.Sync(); err != nil {
			return nil, err
		}
	} else {
		raw, err := io.ReadAll(io.LimitReader(lock, 128))
		if err != nil {
			return nil, err
		}
		var valid bool
		id, valid = strings.CutPrefix(string(raw), volumeFormat)
		if _, err := hex.DecodeString(id); err != nil || !valid || len(id) != 32 {
			return nil, errors.New("invalid volume format")
		}
	}
	for _, dir := range []struct {
		path string
		mode os.FileMode
	}{{root, 0755}, {state, 0700}, {work, 0711}} {
		if fresh && dir.path != root {
			if err := os.MkdirAll(dir.path, dir.mode); err != nil {
				return nil, err
			}
		}
		st, err := os.Lstat(dir.path)
		if err != nil || !st.IsDir() {
			return nil, errors.New("volume directory is missing or invalid")
		}
		if err := os.Chmod(dir.path, dir.mode); err != nil {
			return nil, err
		}
	}
	if !fresh && external == nil {
		st, err := os.Lstat(dbPath)
		if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
			return nil, errors.New("missing or invalid state database")
		}
	}
	expected := ""
	if !fresh {
		expected = id
	}
	st := external
	if st == nil {
		st, err = openSQLite(dbPath, expected)
		if err != nil {
			return nil, err
		}
	} else {
		if !fresh {
			if err = st.checkVolume(false, id); err != nil {
				return nil, err
			}
		}
		if err = st.db.AutoMigrate(&volumeBinding{}, &AuditRow{}); err != nil {
			return nil, errors.New("cannot initialize PostgreSQL workspace schema")
		}
	}
	if fresh {
		if err := st.db.Create(&volumeBinding{Slot: 1, VolumeID: id}).Error; err != nil {
			_ = st.Close()
			return nil, err
		}
	}
	st.volumeID = id
	st.lock = lock
	retained = true
	return st, nil
}

func (s *Store) VolumeID() string { return s.volumeID }

func isEmptyOrMissingDir(path string) bool {
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return true
	}
	if err != nil || !st.IsDir() {
		return false
	}
	entries, err := os.ReadDir(path)
	return err == nil && len(entries) == 0
}
