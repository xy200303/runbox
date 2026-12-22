package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/store"
	"github.com/xy200303/runbox/sdk/go"
)

func TestSweep(t *testing.T) {
	executor := newTestRunner(t, func(options *config.Runner) { options.Retention = time.Hour })
	if _, err := executor.SaveFile(context.Background(), testID("alice"), "old.txt", strings.NewReader("old"), 3); err != nil {
		t.Fatalf("save: %v", err)
	}
	workspace := executor.workspace(testKey(t, "alice"))
	if err := os.WriteFile(filepath.Join(workspace, "out", "deliver.txt"), []byte("payload"), 0o600); err != nil {
		t.Fatalf("write out: %v", err)
	}
	if swept, err := executor.Sweep(context.Background()); err != nil || swept != 0 {
		t.Fatalf("active workspace swept: %v %v", swept, err)
	}
	swept, err := executor.sweepAt(context.Background(), time.Now().Add(48*time.Hour))
	if err != nil || swept != 1 {
		t.Fatalf("sweep: %d, %v", swept, err)
	}
	if _, err := os.Stat(workspace); !os.IsNotExist(err) {
		t.Fatal("expired workspace still exists")
	}
	if _, err := os.Stat(filepath.Join(workspace, "out", "deliver.txt")); !os.IsNotExist(err) {
		t.Fatal("swept workspace file still exists")
	}
}

func TestDeleteWorkspaceReleasesUID(t *testing.T) {
	root := runnerTestRoot(t)
	// Two UIDs only: exhausting them is easy to arrange.
	r := newTestRunnerAt(t, root, func(options *config.Runner) {
		options.UIDMin = 20000
		options.UIDMax = 20002
	})
	ctx := context.Background()
	first := sandbox.NewIdentity("recycle-a")
	second := sandbox.NewIdentity("recycle-b")
	third := sandbox.NewIdentity("recycle-c")

	for _, identity := range []sandbox.Identity{first, second} {
		if _, err := r.Exec(ctx, identity, "true", 0); err != nil {
			t.Fatalf("warm %v: %v", identity, err)
		}
	}
	if _, err := r.Exec(ctx, third, "true", 0); err == nil || apiCode(t, err) != "uid_exhausted" {
		t.Fatalf("third identity should exhaust the pool, got %v", err)
	}

	key, err := first.CanonicalKey()
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	if err := r.DeleteWorkspace(ctx, first); err != nil {
		t.Fatalf("delete workspace: %v", err)
	}
	if _, err := persisted(t, r, key); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("identity row must be removed so the UID can be reused")
	}
	if _, err := r.Exec(ctx, third, "true", 0); err != nil {
		t.Fatalf("freed UID should be reusable: %v", err)
	}
}
