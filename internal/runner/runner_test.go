package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/xy200303/runbox/sdk/go"
)

func TestReady(t *testing.T) {
	executor := newTestRunner(t, nil)
	if err := executor.Ready(context.Background()); err != nil {
		t.Fatalf("ready: %v", err)
	}
	if err := executor.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := os.RemoveAll(executor.stateRoot); err != nil {
		t.Fatalf("remove state: %v", err)
	}
	if err := executor.Ready(context.Background()); err == nil {
		t.Fatal("missing state directory must fail readiness")
	}
}

func TestIdentityMetadata(t *testing.T) {
	executor := newTestRunner(t, nil)
	ctx := context.Background()
	scoped := sandbox.ScopedIdentity("tenant-a", "alice")
	scopedKey, err := scoped.CanonicalKey()
	if err != nil {
		t.Fatalf("scoped key: %v", err)
	}
	if _, err := executor.SaveFile(ctx, scoped, "meta.txt", strings.NewReader("x"), 1); err != nil {
		t.Fatalf("save scoped: %v", err)
	}
	record, err := persisted(t, executor, scopedKey)
	if err != nil {
		t.Fatalf("get scoped metadata: %v", err)
	}
	if record.Mode != "scoped" || record.Namespace != "tenant-a" || record.Principal != "alice" {
		t.Fatalf("unexpected scoped metadata: %+v", record)
	}
	if record.UID < int64(executor.opts.UIDMin) || record.UID >= int64(executor.opts.UIDMax) {
		t.Fatalf("uid %d outside pool", record.UID)
	}

	token := sandbox.TokenIdentity("01J-token-value")
	tokenKey, err := token.CanonicalKey()
	if err != nil {
		t.Fatalf("token key: %v", err)
	}
	if _, err := executor.SaveFile(ctx, token, "token.txt", strings.NewReader("x"), 1); err != nil {
		t.Fatalf("save token: %v", err)
	}
	tokenRecord, err := persisted(t, executor, tokenKey)
	if err != nil {
		t.Fatalf("get token metadata: %v", err)
	}
	if tokenRecord.Mode != "token" || tokenRecord.Namespace != "" || tokenRecord.Principal != "" {
		t.Fatalf("unexpected token metadata: %+v", tokenRecord)
	}
	if strings.Contains(fmt.Sprint(tokenRecord), "01J-token-value") {
		t.Fatal("token must not be persisted in metadata")
	}
}

func TestUIDMappingPersistsAcrossRestart(t *testing.T) {
	root := t.TempDir()
	first := newTestRunnerAt(t, root, nil)
	key := testKey(t, "alice")
	uid, err := assignedUID(t, first, "alice")
	if err != nil {
		t.Fatalf("first uid: %v", err)
	}
	record, err := persisted(t, first, key)
	if err != nil || record.UID != int64(uid) {
		t.Fatalf("persisted record: %+v, %v", record, err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("close first: %v", err)
	}

	second := newTestRunnerAt(t, root, nil)
	got, err := assignedUID(t, second, "alice")
	if err != nil {
		t.Fatalf("second uid: %v", err)
	}
	if got != uid {
		t.Fatalf("uid changed across restart: %d -> %d", uid, got)
	}
	other, err := assignedUID(t, second, "bob")
	if err != nil {
		t.Fatalf("bob uid: %v", err)
	}
	if other == uid {
		t.Fatalf("two identities share uid %d", uid)
	}
}

func assignedUID(t *testing.T, r *Runner, id string) (int, error) {
	t.Helper()
	if _, err := r.SaveFile(context.Background(), testID(id), "hello.txt", strings.NewReader("hello"), 5); err != nil {
		return 0, err
	}
	row, err := persisted(t, r, testKey(t, id))
	return int(row.UID), err
}

func TestWorkspaceRootsAreNotListable(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("directory permissions are only enforced on Linux")
	}
	root := t.TempDir()
	newTestRunnerAt(t, root, nil)

	cases := []struct {
		path string
		mode os.FileMode
	}{
		{root, 0o755},
		{filepath.Join(root, "workspaces"), 0o711},
		{filepath.Join(root, "state"), 0o700},
		{filepath.Join(root, "state", "runbox.db"), 0o600},
	}
	for _, testCase := range cases {
		info, err := os.Stat(testCase.path)
		if err != nil {
			t.Fatalf("%s: %v", testCase.path, err)
		}
		if got := info.Mode().Perm(); got != testCase.mode {
			t.Fatalf("%s mode = %o, want %o", testCase.path, got, testCase.mode)
		}
	}
}
