package database

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVolumeLockAndBinding(t *testing.T) {
	root := t.TempDir()
	st, err := OpenVolume(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	id := st.VolumeID()
	if id == "" {
		t.Fatal("missing volume ID")
	}
	if other, err := OpenVolume(root); err == nil {
		other.Close()
		t.Fatal("second opener obtained exclusive access")
	}
	if err = st.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenVolume(root)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.VolumeID() != id {
		t.Fatal("volume identifier changed after restart")
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	unrelated := t.TempDir()
	third, err := OpenVolume(unrelated)
	if err != nil {
		t.Fatal(err)
	}
	if err := third.Close(); err != nil {
		t.Fatal(err)
	}
	foreign, err := os.ReadFile(filepath.Join(unrelated, ".runbox-volume"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, ".runbox-volume"), foreign, 0600); err != nil {
		t.Fatal(err)
	}
	if bad, err := OpenVolume(root); err == nil {
		bad.Close()
		t.Fatal("accepted another volume's marker")
	}
	dbPath := filepath.Join(root, "state", "runbox.db")
	if err = os.Remove(dbPath); err != nil {
		t.Fatal(err)
	}
	if bad, err := OpenVolume(root); err == nil {
		bad.Close()
		t.Fatal("started with missing database")
	}
	if _, err = os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatal("created replacement database")
	}
}

func TestRejectUnmarkedStateWithoutTouchingData(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "state", "runbox.db")
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("legacy"), 0600); err != nil {
		t.Fatal(err)
	}
	if st, err := OpenVolume(root); err == nil {
		st.Close()
		t.Fatal("adopted unmarked volume")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "legacy" {
		t.Fatal("old database changed")
	}
	if _, err := os.Stat(filepath.Join(root, ".runbox-volume")); !os.IsNotExist(err) {
		t.Fatal("unexpected marker")
	}
}

func TestFreshVolumeAllowsPrecreatedEmptyPackageDirs(t *testing.T) {
	// Simulates .deb/.rpm postinst creating empty /var/lib/runbox/{state,workspaces}
	// directories before runboxd starts for the first time.
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "workspaces"), 0711); err != nil {
		t.Fatal(err)
	}
	st, err := OpenVolume(root)
	if err != nil {
		t.Fatalf("expected fresh volume initialization on empty precreated dirs, got: %v", err)
	}
	if st.VolumeID() == "" {
		_ = st.Close()
		t.Fatal("expected non-empty volume ID")
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// Non-empty unmarked workspaces/ must still be rejected without touching files.
	root2 := t.TempDir()
	wsDir := filepath.Join(root2, "workspaces", "existing_ws")
	if err := os.MkdirAll(wsDir, 0700); err != nil {
		t.Fatal(err)
	}
	if bad, err := OpenVolume(root2); err == nil {
		_ = bad.Close()
		t.Fatal("expected non-empty unmarked workspaces/ to be rejected")
	}
}
