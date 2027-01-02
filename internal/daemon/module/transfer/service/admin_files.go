package service

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	"github.com/xy200303/runbox/internal/executor/proc"
	"github.com/xy200303/runbox/internal/shared/workspace"
	"github.com/xy200303/runbox/internal/shared/workspace/fileops"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type byteCounter struct {
	w io.Writer
	n int64
}

func (b *byteCounter) Write(p []byte) (int, error) {
	n, err := b.w.Write(p)
	b.n += int64(n)
	return n, err
}

func mkdirAllInRoot(root *os.Root, rel string, uid int) error {
	parts := strings.Split(rel, "/")
	cur := ""
	for _, p := range parts {
		if p == "" || p == "." {
			continue
		}
		if cur == "" {
			cur = p
		} else {
			cur += "/" + p
		}
		if err := root.Mkdir(cur, 0700); err != nil && !os.IsExist(err) {
			return fmt.Errorf("mkdir %s: %w", cur, err)
		}
		if uid > 0 {
			_ = os.Lchown(filepath.Join(root.Name(), filepath.FromSlash(cur)), uid, uid)
		}
	}
	return nil
}

// AdminFile uses the registered directory and credentials without provisioning,
// refreshing last access or preventing concurrent business requests.
func (s *Service) AdminFile(ctx context.Context, req contract.AdminFileRequest) (contract.AdminFileResult, error) {
	var empty contract.AdminFileResult
	key := req.Key
	if !sandbox.ValidKey(key) || s.identities == nil {
		return empty, sandbox.NotFound("workspace not found")
	}
	release, ok := s.exec.PinWorkspace(key)
	if !ok || s.moving(key) {
		if ok {
			release()
		}
		return empty, migrationBusy()
	}
	defer release()
	uid, ok := s.identities.Lookup(key)
	if !ok {
		return empty, sandbox.NotFound("workspace not found")
	}
	if !proc.CanDropPrivileges() {
		uid = 0
	} else if uid <= 0 {
		return empty, sandbox.Forbidden("workspace unavailable")
	}
	dir := s.workspacePath(key)
	if err := workspace.VerifyRoot(dir, uid); err != nil {
		return empty, sandbox.NotFound("workspace not found")
	}
	op := fileops.Request{Op: fileops.Browse, Path: req.Path, Offset: req.Offset}
	switch {
	case req.Operation != nil:
		op.Op, op.Operation = fileops.Manage, req.Operation
	case req.Transfer != nil:
		t := req.Transfer
		if _, err := sandbox.NormalizeRel(req.Path); err != nil {
			return empty, err
		}
		if TransferPermission(t.Method) == "" || t.ParentID == "" {
			return empty, sandbox.BadRequest("invalid transfer")
		}
		until := time.Now().UTC().Add(time.Minute)
		if t.ExpiresAt != nil && t.ExpiresAt.Before(until) {
			until = *t.ExpiresAt
		}
		if !until.After(time.Now()) {
			return empty, sandbox.Unauthorized("expired Admin token")
		}
		// This is a path and method grant, not a second upload budget. The data
		// handler evaluates the live policy, including chunked bodies, at use time.
		grant := TransferGrant{
			Admin: true, Subject: key, Volume: s.volumeID,
			Group: s.identities.LookupGroup(key), Namespace: s.identities.LookupNamespace(key),
			Parent: t.ParentID, ExpiresAt: until,
			TransferRequest: sandbox.TransferRequest{
				Path: req.Path, Method: t.Method, Origin: t.Origin, MaxBytes: math.MaxInt64,
			},
		}
		signed, err := s.storeTransfer(ctx, grant, true, t.Endpoint)
		if err != nil {
			return empty, err
		}
		return contract.AdminFileResult{Transfer: &sandbox.WorkspaceTransfer{URL: signed.URL, ExpiresAt: until}}, nil
	case req.Text:
		op.Op, op.Content, op.Limit = fileops.EditorText, req.Content, contract.MaxEditorBytes
	}
	if req.Content != nil || (op.Operation != nil && (op.Operation.Action == "copy" || op.Operation.Action == "create" || op.Operation.Action == "mkdir")) {
		if err := s.admission.CheckAllocation(dir); err != nil {
			return empty, err
		}
		ns := s.identities.LookupNamespace(key)
		budget := s.admission.EffectiveBudget(key, ns)
		maxUpload := s.opts.MaxUploadBytes
		if sp, ok := s.ResolveSpaceSpec(ctx, s.identities.LookupGroup(key), ns); ok && sp.MaxUploadBytes > 0 {
			maxUpload = sp.MaxUploadBytes
		}
		op.Limit = budget.Upload(maxUpload)
		if op.Op == fileops.EditorText {
			op.Limit = min(op.Limit, contract.MaxEditorBytes)
		}
	}
	result, err := s.files.Do(ctx, dir, uid, op, nil)
	return contract.AdminFileResult{Directory: result.Directory, Content: result.Content, Outcomes: result.Outcomes}, err
}
