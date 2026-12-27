package service

import (
	"context"
	"errors"
	"github.com/xy200303/runbox/internal/daemon/module/cluster/dto"
	transfer "github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

type recoveryStore struct {
	Store
	row  Migration
	done bool
}

func (s *recoveryStore) PendingMigrations(context.Context, time.Time) ([]Migration, error) {
	return []Migration{s.row}, nil
}
func (s *recoveryStore) DecideMigration(_ context.Context, x Migration, _, _ string, _ int64) error {
	if s.row.Phase != Copying {
		return errors.New("already decided")
	}
	s.row = x
	return nil
}
func (s *recoveryStore) ForgetMigration(_ context.Context, x Migration) error {
	s.done = true
	return nil
}

func TestRecoverInterruptedDecisions(t *testing.T) {
	for _, failure := range []string{"activate", "retire", "abort"} {
		t.Run(failure, func(t *testing.T) {
			// Both epochs share a probe recorder. A fresh controller sees only
			// the persistent decision left by the previous process.
			s := &recoveryStore{row: Migration{ID: "m", Subject: "workspace", SourceEpoch: "src", TargetEpoch: "dst", Phase: Committed}}
			if failure == "abort" {
				s.row.Phase = Copying
			}
			var calls []string
			failed := false
			handler := func(ctx context.Context, epoch string, p dto.Probe) (dto.Report, error) {
				calls = append(calls, epoch+"/"+p.Kind)
				if p.Migrate.ID != "m" {
					t.Error("lost move ID")
				}
				if p.Kind == failure && !failed {
					failed = true
					return dto.Report{Failed: true}, nil
				}
				return dto.Report{}, nil
			}
			first := Controller{store: s, localHandler: handler}
			if err := first.RecoverMigrations(t.Context()); err == nil || s.done {
				t.Fatal("failed decision forgotten")
			}
			if failure == "activate" && slices.Contains(calls, "src/retire") {
				t.Fatal("deleted source before destination confirmation")
			}
			second := Controller{store: s, localHandler: handler}
			if err := second.RecoverMigrations(t.Context()); err != nil || !s.done {
				t.Fatalf("retry: %v", err)
			}
			if failure == "abort" {
				if s.row.Phase != Aborting || slices.Contains(calls, "src/retire") || !slices.Contains(calls, "dst/abort") {
					t.Fatal(calls)
				}
			} else if !slices.Equal(calls[len(calls)-2:], []string{"dst/activate", "src/retire"}) {
				t.Fatal(calls)
			}
		})
	}
}

type exportHost struct {
	transfer.WorkspaceHost
	aborted bool
}

func (h *exportHost) ExportWorkspaceTar(_ context.Context, _ transfer.Migration, out io.Writer, _ func() error) (int64, error) {
	n, err := out.Write([]byte("archive"))
	return int64(n), err
}
func (h *exportHost) FinishMigration(_ context.Context, _ transfer.Migration, kind string) error {
	h.aborted = kind == "abort"
	return nil
}

func TestStreamRejectAfterExport(t *testing.T) {
	for _, code := range []int{200, 409} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(code) // even a 200 without a staging receipt is not a commit
		}))
		host := new(exportHost)
		_, err := streamWorkspaceOut(t.Context(), *srv.Client(), host, nil, dto.MigrateOrder{ID: "a", Subject: "key", TargetEndpoint: srv.URL})
		srv.Close()
		if err == nil || !host.aborted {
			t.Fatalf("status %d: source not released", code)
		}
	}
}
