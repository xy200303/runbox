package runner

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/workspace"
)

type pausedUpload struct {
	enter   chan<- struct{}
	resume  <-chan struct{}
	started bool
}

func (p *pausedUpload) Read(buf []byte) (int, error) {
	if p.started {
		return 0, io.EOF
	}
	p.started = true
	p.enter <- struct{}{}
	<-p.resume
	return copy(buf, "full"), nil
}

func TestParallelUploadsDoNotBlockSameIdentity(t *testing.T) {
	r := newTestRunner(t, nil)
	id := testID("concurrent")
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	const n = 8
	enter := make(chan struct{}, n)
	resume := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(resume) })
	defer unblock()
	done := make(chan error, n)
	for i := range n {
		go func() {
			_, err := r.SaveFile(ctx, id, fmt.Sprintf("group/%d", i), &pausedUpload{enter: enter, resume: resume}, 4)
			done <- err
		}()
	}
	for range n {
		select {
		case <-enter:
		case err := <-done:
			t.Fatalf("stream ended before the barrier: %v", err)
		case <-ctx.Done():
			t.Fatal("streams serialized")
		}
	}
	if err := r.DeleteWorkspace(ctx, id); err == nil || apiCode(t, err) != "busy" {
		t.Fatal("recycled an active UID")
	}
	if _, err := r.ChangeText(ctx, id, "group/note", workspace.TextChange{Content: []byte("ready")}); err != nil {
		t.Fatal(err)
	}
	f, _, err := r.OpenPath(ctx, id, "group/note")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if result, err := r.Exec(ctx, id, echoCommand("ok"), 5*time.Second); err != nil || result.ExitCode != 0 {
		t.Fatal("command failed", err)
	}
	if content := readAll(t, f); content != "ready" {
		t.Fatal("bad download")
	}
	unblock()
	for range n {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	rows, err := r.State().All()
	if err != nil || len(rows) != 1 {
		t.Fatal("simultaneous creation must allocate one UID", err)
	}
}

func TestOnlyGatewayLimitsTransfersAndCommands(t *testing.T) {
	r := newTestRunner(t, func(o *config.Runner) { o.MaxConcurrency = 1 })
	id, ctx := testID("shared"), t.Context()
	if _, err := r.SaveFile(ctx, id, "file", strings.NewReader("ready"), 5); err != nil {
		t.Fatal(err)
	}
	f, _, err := r.OpenPath(ctx, id, "file")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := r.Exec(ctx, id, echoCommand("busy"), time.Second); err == nil || apiCode(t, err) != "busy" {
		t.Fatal("download did not hold gateway permit")
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Exec(ctx, id, echoCommand("ok"), 5*time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentAtomicOverwrite(t *testing.T) {
	r := newTestRunner(t, nil)
	id, ctx := testID("writers"), t.Context()
	if _, err := r.SaveFile(ctx, id, "target", strings.NewReader("old"), 3); err != nil {
		t.Fatal(err)
	}
	enter, resume := make(chan struct{}, 1), make(chan struct{})
	done := make(chan error, 1)
	unblock := sync.OnceFunc(func() { close(resume) })
	defer unblock()
	go func() {
		_, err := r.SaveFile(ctx, id, "target", &pausedUpload{enter: enter, resume: resume}, 4)
		done <- err
	}()
	select {
	case <-enter:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("first write failed to start")
	}
	if _, err := r.SaveFile(ctx, id, "target", strings.NewReader("other"), 5); err != nil {
		t.Fatal(err)
	}
	unblock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	f, _, err := r.OpenPath(ctx, id, "target")
	if err != nil {
		t.Fatal(err)
	}
	if content := readAll(t, f); content != "full" {
		t.Fatalf("last complete write lost: %s", content)
	}
}
