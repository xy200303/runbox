//go:build linux || windows || darwin

package workspace

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func TestManageWorkspaceFiles(t *testing.T) {
	root := t.TempDir()
	run := func(op sandbox.FileOperation, limit int64, want ...string) {
		t.Helper()
		got, err := Manage(root, op, limit)
		if err != nil || len(got) != len(want) {
			t.Fatalf("manage: %v %v", got, err)
		}
		for i, code := range want {
			if got[i].Error != code || got[i].Path != op.Paths[i] {
				t.Fatalf("%s: %+v want %s", op.Action, got[i], code)
			}
		}
	}
	for _, folder := range []string{"a", "b", "a/sub"} {
		run(sandbox.FileOperation{Action: "mkdir", Paths: []string{folder}}, 0, "")
	}
	put := func(limit int64) error {
		return CreateUpload(root, "a/sub/file", bytes.NewReader([]byte{1, 0, 2}), limit)
	}
	if put(2) == nil {
		t.Fatal("oversized upload was accepted")
	}
	if err := put(3); err != nil {
		t.Fatal(err)
	}
	if put(3) == nil {
		t.Fatal("existing file was replaced")
	}
	cp := sandbox.FileOperation{Action: "copy", Paths: []string{"a"}, Destination: "b"}
	run(cp, 2, "too_large")
	if entries, err := os.ReadDir(filepath.Join(root, "b")); err != nil || len(entries) > 0 {
		t.Fatalf("partial output %v %v", entries, err)
	}
	run(cp, 3, "")
	run(cp, 3, "exists")
	run(sandbox.FileOperation{Action: "move", Paths: []string{"b/a", "b/gone"}}, 0, "exists", "not_found")
	run(sandbox.FileOperation{Action: "rename", Paths: []string{"b/a"}, Destination: "副本"}, 0, "")
	run(sandbox.FileOperation{Action: "move", Paths: []string{"b/副本"}}, 0, "")
	run(sandbox.FileOperation{Action: "delete", Paths: []string{"a", "b"}}, 0, "", "")
	data, err := os.ReadFile(filepath.Join(root, "副本", "sub", "file"))
	if err != nil || string(data) != string([]byte{1, 0, 2}) {
		t.Fatalf("wrong binary %v %v", data, err)
	}
	for _, op := range []sandbox.FileOperation{
		{Action: "delete", Paths: []string{"副本", "../other"}},
		{Action: "copy", Paths: []string{"副本"}, Destination: "副本/sub"},
		{Action: "move", Paths: []string{"副本"}, Destination: "../other"},
		{Action: "rename", Paths: []string{"副本"}, Destination: ".."},
		{Action: "delete", Paths: []string{"."}},
	} {
		if _, err := Manage(root, op, 3); err == nil {
			t.Fatal("invalid operation accepted", op)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "副本")); err != nil {
		t.Fatal("invalid batch caused a mutation")
	}
}
