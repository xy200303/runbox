// Package service manages host bare-disk workspaces, presigned transfers, tar migration streams, and sweeps.
package service

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xy200303/runbox/internal/daemon/infrastructure/cache"
	assetscontract "github.com/xy200303/runbox/internal/daemon/module/assets/contract"
	authcontract "github.com/xy200303/runbox/internal/daemon/module/auth/contract"
	"github.com/xy200303/runbox/internal/daemon/module/transfer/contract"
	"github.com/xy200303/runbox/internal/executor/proc"
	execservice "github.com/xy200303/runbox/internal/executor/service"
	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/caller"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/monitor"
	"github.com/xy200303/runbox/internal/shared/workspace"
	"github.com/xy200303/runbox/internal/shared/workspace/fileops"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const TransferPrefix = "rbt_"

type workspaceRoot struct {
	ready chan struct{}
	uid   int
	err   error
}

type Options struct {
	Assets      assetscontract.Views
	Runner      config.Runner
	VolumeID    string
	PingState   func(context.Context) error
	Identities  authcontract.IdentityDirectory
	Admission   *admission.Admission
	Cache       cache.Cache
	SpaceLookup func(string) (sandbox.SpaceSpec, bool)
	Logger      *slog.Logger
}

type Service struct {
	assets         assetscontract.Views
	opts           config.Runner
	volumeID       string
	pingState      func(context.Context) error
	identities     authcontract.IdentityDirectory
	admission      *admission.Admission
	cache          cache.Cache
	spaceLookup    func(string) (sandbox.SpaceSpec, bool)
	files          *fileops.Pool
	exec           *execservice.Service
	log            *slog.Logger
	root           string
	workspacesRoot string
	stateRoot      string
	roots          sync.Map
	migrations     sync.Map // subject -> migrationMarker, persisted across node restarts
	transferKey    []byte
}

var _ contract.WorkspaceHost = (*Service)(nil)

func Open(opts Options) (*Service, error) {
	if err := opts.Runner.Validate(); err != nil {
		return nil, err
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	root, err := filepath.Abs(opts.Runner.Root)
	if err != nil {
		return nil, fmt.Errorf("resolve root: %w", err)
	}
	fp := fileops.NewPool()
	s := &Service{
		assets:         opts.Assets,
		opts:           opts.Runner,
		volumeID:       opts.VolumeID,
		pingState:      opts.PingState,
		identities:     opts.Identities,
		admission:      opts.Admission,
		cache:          opts.Cache,
		spaceLookup:    opts.SpaceLookup,
		files:          fp,
		log:            logger,
		root:           root,
		workspacesRoot: filepath.Join(root, "workspaces"),
		stateRoot:      filepath.Join(root, "state"),
		transferKey:    []byte(rand.Text() + rand.Text()),
	}
	if opts.Assets != nil && opts.Identities != nil {
		fp.ResolveView = func(dir string) (workspace.View, error) {
			key := filepath.Base(dir)
			if !sandbox.ValidKey(key) {
				return workspace.View{}, sandbox.Forbidden("invalid workspace")
			}
			v, err := opts.Assets.View(opts.Identities.LookupGroup(key))
			if err == nil && len(v.Targets) > 0 {
				err = v.CheckConflicts(dir)
			}
			return v, err
		}
	}
	execSvc, err := execservice.Open(opts.Runner, execservice.Options{
		TenantMode:  execservice.TenantMulti,
		Admission:   opts.Admission,
		Files:       fp,
		Locator:     s.locateWorkspace,
		Deleter:     s.cleanup,
		SpaceLookup: opts.SpaceLookup,
	}, logger)
	if err != nil {
		fp.Close()
		return nil, err
	}
	s.exec = execSvc
	if err := s.loadMigrations(); err != nil {
		_ = s.Close()
		return nil, err
	}
	if err := s.verifyWorkspaces(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

func (s *Service) SetSpaceLookup(fn func(string) (sandbox.SpaceSpec, bool)) {
	s.spaceLookup = fn
	if s.exec != nil {
		s.exec.SetSpaceLookup(fn)
	}
}

func (s *Service) Executor() *execservice.Service { return s.exec }
func (s *Service) VolumeID() string               { return s.volumeID }
func (s *Service) WorkspacesDir() string          { return s.workspacesRoot }

func (s *Service) Close() error {
	if s == nil {
		return nil
	}
	if s.exec != nil {
		_ = s.exec.Close()
	}
	if s.files != nil {
		s.files.Close()
	}
	return nil
}

func (s *Service) Ready(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, dir := range []string{s.root, s.workspacesRoot, s.stateRoot} {
		info, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s is not a directory", dir)
		}
	}
	probe, err := os.CreateTemp(s.stateRoot, ".ready-*")
	if err != nil {
		return fmt.Errorf("state directory is not writable: %w", err)
	}
	name := probe.Name()
	closeErr := probe.Close()
	removeErr := os.Remove(name)
	if closeErr != nil {
		return closeErr
	}
	if removeErr != nil {
		return removeErr
	}
	if s.pingState != nil {
		return s.pingState(ctx)
	}
	return nil
}

func HasDedicatedSpacePool(sp sandbox.SpaceSpec) bool {
	name := strings.TrimSpace(sp.Name)
	return name != "" && name != "default"
}

func (s *Service) ResolveSpaceSpec(ctx context.Context, group, namespace string) (sandbox.SpaceSpec, bool) {
	if sp, ok := caller.SpaceFromContext(ctx); ok {
		return sp, true
	}
	if s.spaceLookup != nil {
		if group != "" && group != "default" {
			if sp, ok := s.spaceLookup(group); ok {
				return sp, true
			}
		}
		if namespace != "" && namespace != "default" {
			return s.spaceLookup(namespace)
		}
	}
	return sandbox.SpaceSpec{}, false
}

func (s *Service) ResolveSpaceRoot(sp sandbox.SpaceSpec) string {
	if !HasDedicatedSpacePool(sp) {
		return ""
	}
	if raw := strings.TrimSpace(sp.WorkspaceDir); raw != "" {
		if filepath.IsAbs(raw) {
			return filepath.Clean(raw)
		}
		return filepath.Join(s.root, raw)
	}
	name := strings.TrimSpace(sp.Name)
	legacyPath := filepath.Join(s.root, "spaces", name)
	if info, err := os.Stat(legacyPath); err == nil && info.IsDir() {
		return legacyPath
	}
	return filepath.Join(s.root, "groups", name)
}

func (s *Service) workspacePath(key string) string {
	if s.identities != nil {
		if customRoot := s.identities.LookupDir(key); customRoot != "" {
			return filepath.Join(customRoot, key)
		}
	}
	return filepath.Join(s.workspacesRoot, key)
}

func (s *Service) verifyWorkspaces() error {
	entries, err := os.ReadDir(s.workspacesRoot)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == ".incoming" && entry.IsDir() {
			continue
		}
		uid, ok := s.identities.Lookup(entry.Name())
		if !ok || !entry.IsDir() || s.identities.LookupDir(entry.Name()) != "" {
			return fmt.Errorf("unmapped or invalid workspace on volume")
		}
		if !proc.CanDropPrivileges() {
			uid = 0
		}
		if err := workspace.VerifyRoot(s.workspacePath(entry.Name()), uid); err != nil {
			return err
		}
		s.roots.Store(entry.Name(), &workspaceRoot{uid: uid})
	}
	for key, uid := range s.identities.CustomWorkspaces() {
		dir := s.workspacePath(key)
		if _, statErr := os.Lstat(dir); os.IsNotExist(statErr) {
			continue
		}
		diskUID := uid
		if !proc.CanDropPrivileges() {
			diskUID = 0
		}
		if err := workspace.VerifyRoot(dir, diskUID); err != nil {
			return err
		}
		s.roots.Store(key, &workspaceRoot{uid: diskUID})
	}
	return nil
}

func (s *Service) prepare(c caller.Caller) (string, int, error) {
	allocRoot := s.workspacesRoot
	if customDir := c.WorkspaceDir(); customDir != "" {
		if err := os.MkdirAll(customDir, 0711); err != nil {
			return "", 0, sandbox.Internal("space workspace directory initialization failed")
		}
		allocRoot = customDir
	}
	if err := s.admission.CheckAllocation(allocRoot); err != nil {
		return "", 0, err
	}
	uid, err := s.identities.Assign(c)
	if err != nil {
		return "", 0, err
	}
	if !proc.CanDropPrivileges() {
		uid = 0
	}
	dir := s.workspacePath(c.Key())
	fresh, err := workspace.EnsureRoot(dir, uid)
	if err != nil {
		return "", 0, sandbox.Internal("workspace initialization failed")
	}
	if fresh {
		if _, err = s.files.Do(context.Background(), dir, uid, fileops.Request{Op: fileops.Initialize}, nil); err != nil {
			_ = os.RemoveAll(dir)
			return "", 0, err
		}
	}
	s.identities.Touch(c.Key())
	return dir, uid, nil
}

func (s *Service) rootUID(ctx context.Context, c caller.Caller, create bool) (int, error) {
	if c.WorkspaceDir() == "" {
		if sp, ok := s.ResolveSpaceSpec(ctx, c.Group(), c.Namespace()); ok {
			if customDir := s.ResolveSpaceRoot(sp); customDir != "" {
				c = c.WithWorkspaceDir(customDir)
			}
		}
	}
	key := c.Key()
	value, loaded := s.roots.Load(key)
	if !loaded {
		if !create {
			return 0, sandbox.NotFound("workspace not found")
		}
		entry := &workspaceRoot{ready: make(chan struct{})}
		value, loaded = s.roots.LoadOrStore(key, entry)
		if !loaded {
			_, entry.uid, entry.err = s.prepare(c)
			if entry.err != nil {
				s.roots.CompareAndDelete(key, entry)
			}
			close(entry.ready)
		}
	}
	entry := value.(*workspaceRoot)
	if entry.ready != nil {
		select {
		case <-ctx.Done():
			return 0, sandbox.NewError(408, "canceled", "request canceled")
		case <-entry.ready:
		}
	}
	return entry.uid, entry.err
}

func (s *Service) locateWorkspace(ctx context.Context, c caller.Caller, create bool) (string, int, func(), error) {
	key := c.Key()
	if s.moving(key) {
		return "", 0, nil, migrationBusy()
	}
	if !create && s.assets != nil {
		v, err := s.assets.View(c.Group())
		if err != nil {
			return "", 0, nil, err
		}
		create = len(v.Targets) > 0
	}
	if !create {
		if _, ok := s.roots.Load(key); !ok {
			return "", 0, nil, sandbox.NotFound("workspace not found")
		}
	}
	uid, err := s.rootUID(ctx, c, create)
	if err != nil {
		return "", 0, nil, err
	}
	return s.workspacePath(key), uid, func() {
		if s.identities != nil {
			s.identities.Touch(key)
		}
	}, nil
}

func (s *Service) PrepareHostIdentity(ctx context.Context, id sandbox.Identity, create bool) (contract.HostIdentity, error) {
	c, err := caller.ResolveContext(ctx, id)
	if err != nil {
		return contract.HostIdentity{}, err
	}
	key := c.Key()
	release, ok := s.exec.PinWorkspace(key)
	if !ok {
		return contract.HostIdentity{}, migrationBusy()
	}
	success := false
	defer func() {
		if !success {
			release()
		}
	}()
	if s.moving(key) {
		return contract.HostIdentity{}, migrationBusy()
	}
	budget := s.admission.EffectiveBudget(key, c.Namespace())
	if !create && s.assets != nil {
		v, err := s.assets.View(c.Group())
		if err != nil {
			return contract.HostIdentity{}, err
		}
		create = len(v.Targets) > 0
	}
	if !create {
		if _, ok := s.roots.Load(key); !ok {
			return contract.HostIdentity{}, sandbox.NotFound("workspace not found")
		}
	}
	var spaceRoot string
	if sp, ok := s.ResolveSpaceSpec(ctx, c.Group(), c.Namespace()); ok {
		spaceRoot = s.ResolveSpaceRoot(sp)
		if spaceRoot != "" {
			c = c.WithWorkspaceDir(spaceRoot)
		}
	}
	if _, err := s.rootUID(ctx, c, create); err != nil {
		return contract.HostIdentity{}, err
	}
	if spaceRoot == "" && s.identities != nil {
		spaceRoot = s.identities.LookupDir(key)
	}
	if spaceRoot == "" {
		spaceRoot = s.workspacesRoot
	}
	uid := s.opts.UIDMin
	if s.identities != nil {
		if assigned, ok := s.identities.Lookup(key); ok && assigned > 0 {
			uid = assigned
		}
	}
	if s.identities != nil {
		s.identities.Touch(key)
	}
	success = true
	return contract.HostIdentity{
		Release:   release,
		Key:       key,
		Group:     c.EffectiveGroup(),
		Namespace: c.Namespace(),
		Dir:       s.workspacePath(key),
		SpaceRoot: spaceRoot,
		UID:       uid,
		Budget:    budget,
	}, nil
}

func (s *Service) TouchIdentity(key string) {
	if s != nil && s.identities != nil {
		s.identities.Touch(key)
	}
}

func (s *Service) AllocateEphemeralUID() int {
	if s == nil || s.opts.UIDMax <= s.opts.UIDMin {
		return 20000
	}
	return s.opts.UIDMax
}

func (s *Service) WritePath(ctx context.Context, id sandbox.Identity, name string, reader io.Reader, size int64) (bool, error) {
	return s.exec.WritePath(ctx, id, name, reader, size)
}

func (s *Service) OpenPath(ctx context.Context, id sandbox.Identity, rel string) (io.ReadCloser, string, error) {
	return s.exec.OpenPath(ctx, id, rel)
}

func (s *Service) Archive(ctx context.Context, id sandbox.Identity, paths []string, writer io.Writer) (int64, error) {
	return s.exec.Archive(ctx, id, paths, writer)
}

func (s *Service) DeleteWorkspace(ctx context.Context, id sandbox.Identity) error {
	return s.exec.DeleteWorkspace(ctx, id)
}

func (s *Service) Tasks(allows func(string) bool) []sandbox.TaskInfo {
	return s.exec.Tasks(allows)
}

func (s *Service) TasksScoped(allows func(group, namespace string) bool) []sandbox.TaskInfo {
	return s.exec.TasksScoped(allows)
}

func (s *Service) StopTask(ctx context.Context, id string, allows func(namespace, key string) bool) (sandbox.TaskInfo, error) {
	return s.exec.StopTask(ctx, id, allows)
}

func (s *Service) cleanup(ctx context.Context, key string) error {
	if s.moving(key) {
		return migrationBusy()
	}
	return s.removeWorkspace(key)
}

func (s *Service) removeWorkspace(key string) error {
	dir := s.workspacePath(key)
	s.files.Drop(dir)
	s.roots.Delete(key)
	return s.identities.Release(key, func(uid int) error {
		if proc.CanDropPrivileges() {
			if err := proc.ReapUID(uid); err != nil {
				return err
			}
		}
		return os.RemoveAll(dir)
	})
}

func (s *Service) PreviewCleanup(seconds int) sandbox.CleanupPreview {
	result := sandbox.CleanupPreview{RetentionSeconds: seconds}
	if s.identities == nil {
		return result
	}
	cutoff := time.Now().Add(-time.Duration(seconds) * time.Second)
	for _, key := range s.identities.IdleBefore(cutoff) {
		if s.moving(key) {
			result.Active++
			continue
		}
		end, ok := s.exec.BeginRemoval(context.Background(), key, false)
		if !ok {
			result.Active++
			continue
		}
		end(false)
		if seen := s.identities.LastSeen(key); !seen.IsZero() && seen.Before(cutoff) {
			result.Eligible++
		}
	}
	return result
}

func (s *Service) Sweep(ctx context.Context) (int, error) {
	now := time.Now()
	if s.identities == nil {
		return 0, nil
	}
	defaultRetention := s.opts.Retention
	if s.admission != nil {
		if seconds := s.admission.Snapshot().RetentionSeconds; seconds > 0 {
			defaultRetention = time.Duration(seconds) * time.Second
		}
	}
	swept := 0
	for _, key := range s.identities.IdleBefore(now) {
		if err := ctx.Err(); err != nil {
			return swept, err
		}
		retention := defaultRetention
		grp := s.identities.LookupGroup(key)
		ns := s.identities.LookupNamespace(key)
		if sp, ok := s.ResolveSpaceSpec(ctx, grp, ns); ok && sp.RetentionSeconds > 0 {
			retention = time.Duration(sp.RetentionSeconds) * time.Second
		}
		cutoff := now.Add(-retention)
		seen := s.identities.LastSeen(key)
		if seen.IsZero() || !seen.Before(cutoff) {
			continue
		}
		if s.moving(key) {
			continue
		}
		end, ok := s.exec.BeginRemoval(ctx, key, false)
		if !ok {
			continue
		}
		removed := false
		if seen := s.identities.LastSeen(key); !seen.IsZero() && seen.Before(cutoff) {
			if err := s.cleanup(ctx, key); err != nil {
				s.log.Warn("workspace cleanup failed", "key", key, "error", err)
			} else {
				removed = true
				swept++
				s.log.Info("workspace expired", "key", key, "idle", now.Sub(seen).String())
			}
		}
		end(removed)
	}
	return swept, nil
}

func (s *Service) Fence() {
	if s.admission != nil {
		s.admission.Close()
	}
	if s.exec != nil {
		_ = s.exec.Close()
	}
	if s.files != nil {
		s.files.Close()
	}
	s.roots.Range(func(key, value any) bool {
		var uid int
		var ok bool
		if s.identities != nil {
			uid, ok = s.identities.Lookup(key.(string))
		} else if entry, valid := value.(*workspaceRoot); valid && entry.uid > 0 {
			uid, ok = entry.uid, true
		}
		if ok && proc.CanDropPrivileges() {
			if err := proc.ReapUID(uid); err != nil {
				s.log.Error("worker fencing failed", "error", err)
			}
		}
		return true
	})
}

// Presigned single-use transfer grants

type TransferGrant struct {
	Admin bool `json:"admin,omitempty"`
	sandbox.TransferRequest
	Subject   string    `json:"subject"`
	Group     string    `json:"group,omitempty"`
	Namespace string    `json:"namespace,omitempty"`
	Volume    string    `json:"volume"`
	Parent    string    `json:"parent"`
	ExpiresAt time.Time `json:"expires_at"`
}

func ValidHTTPSOrigin(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && raw == "https://"+u.Host &&
		!strings.ContainsAny(u.Host, "*,;\\") && !strings.HasSuffix(u.Host, ":")
}

func TransferPermission(method string) string {
	switch method {
	case http.MethodPut:
		return authcontract.Write
	case http.MethodGet:
		return authcontract.Read
	default:
		return ""
	}
}

func transferCacheKey(raw string) string {
	b := sha256.Sum256([]byte(raw))
	return "transfer:" + hex.EncodeToString(b[:])
}

func (s *Service) pathMAC(advertiseURL, method, origin string, q url.Values) []byte {
	mac := hmac.New(sha256.New, s.transferKey)
	mac.Write([]byte(method + "\n" + advertiseURL + "/v1/path\n" + origin + "\n" + q.Encode()))
	return mac.Sum(nil)
}

func (s *Service) SignedPath(advertiseURL, id string, g TransferGrant) string {
	q := url.Values{
		"path":    {g.Path},
		"id":      {id},
		"expires": {strconv.FormatInt(g.ExpiresAt.UnixMilli(), 10)},
	}
	q.Set("signature", hex.EncodeToString(s.pathMAC(advertiseURL, g.Method, g.Origin, q)))
	return advertiseURL + "/v1/path?" + q.Encode()
}

func (s *Service) VerifySignedURL(r *http.Request, q url.Values, advertiseURL string) (string, error) {
	for _, key := range []string{"id", "path", "expires", "signature"} {
		if len(q[key]) != 1 || q.Get(key) == "" {
			return "", sandbox.BadRequest("incomplete or duplicate signed URL parameter")
		}
	}
	if len(q) != 4 || len(r.Header.Values("Authorization")) != 0 || len(r.Header.Values("Origin")) > 1 {
		return "", sandbox.BadRequest("unexpected signed URL parameters or credentials")
	}
	id := q.Get("id")
	sig, err := hex.DecodeString(q.Get("signature"))
	q.Del("signature")
	if err != nil || !strings.HasPrefix(id, "url_") || !hmac.Equal(sig, s.pathMAC(advertiseURL, r.Method, r.Header.Get("Origin"), q)) {
		return "", sandbox.Forbidden("invalid URL signature")
	}
	expiry, err := strconv.ParseInt(q.Get("expires"), 10, 64)
	if err != nil || expiry <= time.Now().UnixMilli() {
		return "", sandbox.Unauthorized("expired URL")
	}
	return id, nil
}

func (s *Service) IssueTransfer(
	ctx context.Context,
	subjectKey, group, namespace string,
	parent authcontract.Token,
	req sandbox.TransferRequest,
	presign bool,
	advertiseURL string,
) (sandbox.Transfer, error) {
	var out sandbox.Transfer
	if _, err := sandbox.NormalizeRel(req.Path); err != nil {
		return out, err
	}
	if req.TTLSeconds == 0 {
		req.TTLSeconds = 60
	}
	permission := TransferPermission(req.Method)
	if permission == "" || req.TTLSeconds < 1 || req.TTLSeconds > 300 || req.MaxBytes <= 0 ||
		(req.Origin != "" && !ValidHTTPSOrigin(req.Origin)) {
		return out, sandbox.BadRequest("expected GET or PUT, positive max_bytes, TTL 1..300 seconds and optional HTTPS origin")
	}
	maxUpload := s.opts.MaxUploadBytes
	if sp, ok := s.ResolveSpaceSpec(ctx, group, namespace); ok && sp.MaxUploadBytes > 0 {
		maxUpload = sp.MaxUploadBytes
	} else if !parent.IsMaster && parent.MaxUploadBytes > 0 {
		maxUpload = parent.MaxUploadBytes
	}
	if req.Method == http.MethodPut && req.MaxBytes > maxUpload {
		return out, sandbox.TooLarge("transfer exceeds upload limit")
	}
	if parent.Digest == "" || !parent.Has(permission) {
		return out, sandbox.Forbidden("transfer not permitted")
	}
	now := time.Now().UTC()
	expires := now.Add(time.Duration(req.TTLSeconds) * time.Second)
	if parent.ExpiresAt != nil && parent.ExpiresAt.Before(expires) {
		expires = *parent.ExpiresAt
	}
	grant := TransferGrant{
		TransferRequest: req,
		Subject:         subjectKey,
		Group:           group,
		Namespace:       namespace,
		Volume:          s.volumeID,
		Parent:          parent.Digest,
		ExpiresAt:       expires,
	}
	return s.storeTransfer(ctx, grant, presign, advertiseURL)
}

func (s *Service) storeTransfer(ctx context.Context, grant TransferGrant, presign bool, advertiseURL string) (sandbox.Transfer, error) {
	var out sandbox.Transfer
	req, expires := grant.TransferRequest, grant.ExpiresAt
	data, err := json.Marshal(grant)
	if err != nil {
		return out, err
	}
	raw := TransferPrefix + rand.Text() + rand.Text()
	out = sandbox.Transfer{Method: req.Method, Path: req.Path, MaxBytes: req.MaxBytes, ExpiresAt: expires}
	if presign {
		raw = "url_" + rand.Text()
		out.URL = s.SignedPath(advertiseURL, raw, grant)
	} else {
		out.Token = raw
	}
	if err := s.cache.Put(ctx, transferCacheKey(raw), string(data), time.Until(expires)); err != nil {
		return sandbox.Transfer{}, sandbox.NewError(503, "unavailable", "temporary state is unavailable")
	}
	return out, nil
}

func (s *Service) TakeTransfer(ctx context.Context, raw string) (TransferGrant, error) {
	data, err := s.cache.Take(ctx, transferCacheKey(raw))
	if err != nil && !errors.Is(err, cache.ErrMiss) {
		return TransferGrant{}, sandbox.NewError(503, "unavailable", "temporary state is unavailable")
	}
	var g TransferGrant
	if err != nil || json.Unmarshal([]byte(data), &g) != nil || !g.ExpiresAt.After(time.Now()) ||
		g.Volume != s.volumeID || g.MaxBytes <= 0 {
		return TransferGrant{}, sandbox.Unauthorized("invalid, expired or consumed transfer token")
	}
	return g, nil
}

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

func (s *Service) History() monitor.Sample { return s.exec.History() }
