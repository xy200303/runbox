package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type testStore struct {
	rules map[string][]sandbox.Mount
	fail  bool
}

func (db *testStore) Load(context.Context) (map[string][]sandbox.Mount, error) { return db.rules, nil }
func (db *testStore) Save(_ context.Context, _, _, group, _, _ string, rules []sandbox.Mount) error {
	if db.fail {
		return errors.New("failed transaction")
	}
	db.rules[group] = rules
	return nil
}

func TestSharedPublication(t *testing.T) {
	ctx := t.Context()
	db := &testStore{rules: map[string][]sandbox.Mount{}}
	dir := t.TempDir()
	s, err := Open(ctx, dir, db, nil, 1024)
	if err != nil {
		t.Fatal(err)
	}
	who := Mutation{Group: "agent"}
	release, err := s.Pin(who.Group)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.BeginDelete(who.Group); err == nil {
		t.Fatal("group removed during shared upload")
	}
	release()
	unlock, err := s.BeginDelete(who.Group)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	upload := func(name, text string) {
		t.Helper()
		if err := s.Upload(ctx, who, name, strings.NewReader(text), false); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"../file", "/private", "foo/../bar", "C:/private", ".runbox-mounts", "a/.runbox-views.json"} {
		if err := s.Upload(ctx, who, name, strings.NewReader(""), false); err == nil {
			t.Fatalf("accepted %q", name)
		}
	}
	upload("library/secret", "private")
	upload("library/report/SKILL.md", "first")
	upload("library/code/SKILL.md", "unchanged")
	rule := sandbox.Mount{Source: "library", Target: "skills", Mode: sandbox.MountChildren}
	if err := s.Mount(ctx, who, rule, false); err != nil {
		t.Fatal(err)
	}
	view, err := s.View(who.Group)
	if err != nil || !view.Contains("skills/report") || view.Contains("skills/secret") || view.Contains("skills/report-new") || !view.Protected("skills") {
		t.Fatal(view, err)
	}
	if _, err := os.Stat(view.Source("skills/secret")); !os.IsNotExist(err) {
		t.Fatal("unpublished secret was visible")
	}
	if s.HasMounts("other") || s.CheckEmpty(who.Group) == nil {
		t.Fatal("group isolation or deletion guard")
	}
	if err := s.Mount(ctx, who, sandbox.Mount{Source: "library", Target: "SKILLS/nested"}, false); err == nil {
		t.Fatal("case-insensitive overlap")
	}
	if err := s.Upload(ctx, who, "library/report/SKILL.md", strings.NewReader("wrong"), true); err == nil {
		t.Fatal("create-only overwrote existing file")
	}
	if err := s.Upload(ctx, who, "library/report/SKILL.md", strings.NewReader(strings.Repeat("x", 1025)), false); err == nil {
		t.Fatal("accepted oversized file")
	}
	db.fail = true
	if err := s.Mount(ctx, who, rule, true); err == nil || !s.HasMounts("agent") {
		t.Fatal("failed removal must restore publication")
	}
	db.fail = false
	if s, err = Open(ctx, dir, db, nil, 1024); err != nil || !s.HasMounts("agent") {
		t.Fatal("restart", err)
	}
	replica, err := Open(ctx, t.TempDir(), nil, nil, 1024)
	if err != nil {
		t.Fatal(err)
	}
	downloads := 0
	corrupt := false
	fetch := func(_ context.Context, group, rev, hash string) (io.ReadCloser, error) {
		if hash == "" {
			m, e := s.Manifest(group, rev)
			b, _ := json.Marshal(m)
			return io.NopCloser(bytes.NewReader(b)), e
		}
		downloads++
		if corrupt {
			return io.NopCloser(strings.NewReader("stale")), nil
		}
		return s.OpenFile(group, rev, hash)
	}
	sync := func() error {
		want := s.Revisions()
		replica.Expect(want)
		return replica.Replicate(ctx, want, fetch)
	}
	if err := sync(); err != nil || downloads != 2 {
		t.Fatal(downloads, err)
	}
	if err := sync(); err != nil || downloads != 2 {
		t.Fatal("unnecessary download", downloads, err)
	}
	remote, _ := replica.View("agent")
	file := remote.Source("skills/report/SKILL.md")
	upload("library/report/SKILL.md", "second")
	corrupt = true
	if err := sync(); err == nil {
		t.Fatal("accepted wrong checksum")
	}
	if _, err := replica.View("agent"); err == nil {
		t.Fatal("stale replica exposed")
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != "first" {
		t.Fatal("partial publication", err)
	}
	corrupt = false
	downloads = 0
	if err := sync(); err != nil || downloads != 1 {
		t.Fatal("retry", downloads, err)
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != "second" {
		t.Fatal("missing update", err)
	}
	if err := s.Mount(ctx, who, rule, true); err != nil {
		t.Fatal(err)
	}
	if err := sync(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("old revision remains accessible")
	}
}
