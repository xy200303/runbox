package workspace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func TestMergedDirectoryPagination(t *testing.T) {
	root := t.TempDir()
	var targets []string
	for i := 0; i < 213; i++ {
		target := fmt.Sprintf("skills/pkg-%03d", i)
		targets = append(targets, target)
	}
	view := View{Root: t.TempDir(), Targets: targets}
	for _, materialized := range []bool{false, true} {
		if materialized {
			if err := os.Mkdir(filepath.Join(root, "skills"), 0700); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 137; i++ {
				if err := os.Mkdir(filepath.Join(root, "skills", fmt.Sprintf("local-%d", i)), 0700); err != nil {
					t.Fatal(err)
				}
			}
		}
		seen := map[string]bool{}
		offset := 0
		for {
			page, err := view.Browse(root, "skills", offset)
			if err != nil || page.ReadOnly || len(page.Entries) > 100 {
				t.Fatal(offset, err, len(page.Entries))
			}
			for _, e := range page.Entries {
				if seen[e.Path] || !e.IsDir || (e.ReadOnly != slices.Contains(targets, e.Path)) {
					t.Fatal("wrong or duplicate entry", e)
				}
				seen[e.Path] = true
			}
			if page.Next == 0 {
				break
			}
			if page.Next <= offset {
				t.Fatal("stalled cursor")
			}
			offset = page.Next
		}
		want := len(targets)
		if materialized {
			want += 137
		}
		if len(seen) != want {
			t.Fatal("missing entry", len(seen), want)
		}
	}
}

func TestProtectedPathsAndMergedArchive(t *testing.T) {
	root, private := t.TempDir(), t.TempDir()
	v := View{Root: root, Targets: []string{"skills/code", "skills/report"}}
	for _, target := range v.Targets {
		if err := MakeDirs(root, target); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(v.Source(target+"/SKILL.md"), []byte("text"), 0444); err != nil {
			t.Fatal(err)
		}
	}
	if err := v.AllowWrite("skills/report-new"); err != nil {
		t.Fatal(err)
	}
	for _, op := range []sandbox.FileOperation{
		{Action: "delete", Paths: []string{"skills"}},
		{Action: "rename", Paths: []string{"skills/other"}, Destination: "code"},
		{Action: "move", Paths: []string{"skills/report"}, Destination: "out"},
		{Action: "copy", Paths: []string{"my.txt"}, Destination: "skills/code"},
	} {
		if err := v.CheckOperation(op); err == nil {
			t.Fatal("allowed mutation", op)
		}
	}
	files, err := BatchViewFiles(context.Background(), private, []string{"skills", "skills/code"}, 4, 8, v)
	if err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
	if _, err := BatchViewFiles(context.Background(), private, []string{"skills"}, 4, 7, v); err == nil {
		t.Fatal("archive exceeded byte limit")
	}
}
