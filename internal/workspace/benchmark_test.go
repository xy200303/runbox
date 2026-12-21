package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// BenchmarkWorkspaceScans measures the filesystem work around a command.
// Files live under out/ so both scans see the same tree.
func BenchmarkWorkspaceScans(b *testing.B) {
	for _, count := range []int{100, 10000} {
		b.Run(fmt.Sprintf("%d_files", count), func(b *testing.B) {
			root := b.TempDir()
			if err := Ensure(root, 0); err != nil {
				b.Fatal(err)
			}
			for i := 0; i < count; i++ {
				name := filepath.Join(root, "out", fmt.Sprintf("%05d.txt", i))
				if err := os.WriteFile(name, []byte("test"), 0o600); err != nil {
					b.Fatal(err)
				}
			}
			b.Run("quota_and_unchanged_outputs", func(b *testing.B) {
				for i := 0; i < b.N; i++ {
					snapshot, err := Scan(root, 1<<30)
					if err != nil {
						b.Fatal(err)
					}
					if got := snapshot.Collect(20, 200<<20); len(got) != 0 {
						b.Fatalf("reported %d unchanged files", len(got))
					}
				}
			})
		})
	}
}
