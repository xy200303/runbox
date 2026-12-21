package runner

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/store"
	"github.com/xy200303/runbox/sdk/go"
)

func newTestRunner(t *testing.T, mutate func(*config.Runner)) *Runner {
	t.Helper()
	return newTestRunnerAt(t, runnerTestRoot(t), mutate)
}

func runnerTestRoot(t *testing.T) string {
	t.Helper()
	// A child running under its workspace UID cannot traverse the private
	// parent of t.TempDir. Put the runner root directly under the system temp dir.
	root, err := os.MkdirTemp("", "runbox-runner-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Errorf("remove runner test root: %v", err)
		}
	})
	return root
}

func newTestRunnerAt(t *testing.T, root string, mutate func(*config.Runner)) *Runner {
	t.Helper()
	options := config.Defaults().Runner
	options.Root = root
	options.UIDMax = 20100
	options.AllowMissingCapabilities = true
	if mutate != nil {
		mutate(&options)
	}
	executor, err := New(options, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("new runner: %v", err)
	}
	t.Cleanup(func() { _ = executor.Close() })
	return executor
}

func testID(id string) sandbox.Identity { return sandbox.TokenIdentity(id) }

func testKey(t *testing.T, id string) string {
	t.Helper()
	key, err := testID(id).CanonicalKey()
	if err != nil {
		t.Fatalf("canonical key for %q: %v", id, err)
	}
	return key
}

func readAll(t *testing.T, reader io.ReadCloser) string {
	t.Helper()
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return string(data)
}

func apiCode(t *testing.T, err error) string {
	t.Helper()
	var apiErr *sandbox.Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *sandbox.Error, got %T: %v", err, err)
	}
	return apiErr.Code
}

// Read through a separate connection so persistence tests do not depend on
// the registry's cache or private fields.
func persisted(t *testing.T, r *Runner, key string) (store.Identity, error) {
	t.Helper()
	db, err := store.Open(filepath.Join(r.stateRoot, "runbox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	return db.Get(key)
}
