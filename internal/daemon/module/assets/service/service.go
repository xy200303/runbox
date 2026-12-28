// Package service owns managed group directories and immutable publication manifests.
package service

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/xy200303/runbox/internal/daemon/module/assets/contract"
	"github.com/xy200303/runbox/internal/shared/admission"
	"github.com/xy200303/runbox/internal/shared/workspace"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

type Store interface {
	Load(context.Context) (map[string][]sandbox.Mount, error)
	Save(context.Context, string, string, string, string, string, []sandbox.Mount) error
}
type Service struct {
	root      string
	db        Store
	gateway   *admission.Admission
	maxUpload int64
	groups    sync.Map
	mu        sync.Mutex
	assigned  map[uint32]string
	expected  atomic.Pointer[map[string]string]
}
type group struct {
	lifecycle             sync.RWMutex
	mu                    sync.Mutex
	rules                 []sandbox.Mount
	name, private, public string
	gid                   uint32
	current               atomic.Pointer[publication]
}
type publication struct {
	manifest contract.Manifest
	digest   string
	view     workspace.View
}
type Mutation struct {
	Actor, Request, Group string
	Limit                 int64
}

func Open(ctx context.Context, root string, db Store, gateway *admission.Admission, maxUpload int64) (*Service, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	s := &Service{root: root, db: db, gateway: gateway, maxUpload: maxUpload, assigned: map[uint32]string{}}
	if db == nil {
		return s, nil
	}
	configs, err := db.Load(ctx)
	if err != nil {
		return nil, err
	}
	for name, rules := range configs {
		g, err := s.get(name)
		if err != nil {
			return nil, err
		}
		g.rules = rules
		if err = g.publish(ctx, rules); err != nil {
			return nil, fmt.Errorf("restore group %s: %w", name, err)
		}
	}
	return s, nil
}
func (s *Service) get(name string) (*group, error) {
	if !sandbox.ValidNamespace(name) {
		return nil, sandbox.BadRequest("invalid group")
	}
	if value, ok := s.groups.Load(name); ok {
		return value.(*group), nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if value, ok := s.groups.Load(name); ok {
		return value.(*group), nil
	}
	hash := sha256.Sum256([]byte(name))
	key := hex.EncodeToString(hash[:])
	gid := binary.BigEndian.Uint32(hash[:4])&0x3fffffff | 0x40000000
	if other := s.assigned[gid]; other != "" && other != name {
		return nil, sandbox.Conflict("group_id_conflict", "shared storage group ID collision")
	}
	parent := filepath.Join(s.root, "published", key)
	g := &group{name: name, gid: gid, private: filepath.Join(s.root, "state", "shared", key), public: filepath.Join(parent, "share")}
	if err := os.MkdirAll(g.private, 0700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(g.public, 0755); err != nil {
		return nil, err
	}
	if os.Geteuid() == 0 {
		if err := os.Chown(parent, 0, int(gid)); err != nil {
			return nil, err
		}
		if err := os.Chmod(parent, 0710); err != nil {
			return nil, err
		}
	}
	// A replica is a disposable cache. An old publication must never be
	// exposed if a rule was removed while this Worker was offline.
	if s.db == nil {
		if err := os.RemoveAll(filepath.Join(g.public, "live")); err != nil {
			return nil, err
		}
	}
	s.assigned[gid] = name
	s.groups.Store(name, g)
	return g, nil
}

func (s *Service) View(name string) (workspace.View, error) {
	if name == "" {
		name = "default"
	}
	var v workspace.View
	var actual string
	if p, ok := s.groups.Load(name); ok {
		if pub := p.(*group).current.Load(); pub != nil {
			actual = pub.digest
			v = pub.view
		}
	}
	if desired := s.expected.Load(); desired != nil && (*desired)[name] != actual {
		return workspace.View{}, sandbox.NewError(503, "shared_sync_pending", "group assets are synchronizing")
	}
	return v, nil
}

func (s *Service) Rules(name string) (sandbox.MountList, error) {
	g, err := s.get(name)
	if err != nil {
		return sandbox.MountList{}, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return sandbox.MountList{Mounts: append([]sandbox.Mount{}, g.rules...)}, nil
}
func (s *Service) Browse(name, rel string, offset int) (sandbox.DirectoryPage, error) {
	g, err := s.get(name)
	if err != nil {
		return sandbox.DirectoryPage{}, err
	}
	return workspace.Browse(g.private, rel, offset)
}
func (s *Service) Download(name, rel string) (*os.File, error) {
	g, err := s.get(name)
	if err != nil {
		return nil, err
	}
	return workspace.OpenRegular(g.private, rel)
}
func checkName(rel string) error {
	norm, err := sandbox.NormalizeRel(rel)
	if err != nil || norm != rel || strings.ContainsAny(rel, "\\:") || strings.ContainsRune(rel, 0) {
		return sandbox.BadRequest("expected a safe relative path")
	}
	for _, part := range strings.Split(rel, "/") {
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || strings.HasPrefix(part, ".runbox-") {
			return sandbox.BadRequest("reserved shared path")
		}
	}
	return nil
}

func normalize(m *sandbox.Mount, rules []sandbox.Mount) error {
	if err := checkName(m.Source); err != nil {
		return err
	}
	if err := checkName(m.Target); err != nil {
		return err
	}
	if m.Mode == "" {
		m.Mode = sandbox.MountDirectory
	}
	if m.Mode != sandbox.MountDirectory && m.Mode != sandbox.MountChildren {
		return sandbox.BadRequest("mode must be directory or children")
	}
	m.ReadOnly = true
	for _, other := range rules {
		a, b := strings.ToLower(other.Target), strings.ToLower(m.Target)
		if other.Target != m.Target && (a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")) {
			return sandbox.Conflict("mount_overlap", "mount targets must not overlap")
		}
	}
	return nil
}
func (s *Service) Mount(ctx context.Context, who Mutation, m sandbox.Mount, remove bool) error {
	g, err := s.get(who.Group)
	if err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := checkName(m.Target); err != nil {
		return err
	}
	rules := slices.DeleteFunc(slices.Clone(g.rules), func(e sandbox.Mount) bool { return e.Target == m.Target })
	action := "mount.delete"
	if !remove {
		if err := normalize(&m, rules); err != nil {
			return err
		}
		if _, err := workspace.Browse(g.private, m.Source, 0); err != nil {
			return err
		}
		rules = append(rules, m)
		slices.SortFunc(rules, func(a, b sandbox.Mount) int { return strings.Compare(a.Target, b.Target) })
		action = "mount.put"
	}
	if slices.Equal(rules, g.rules) {
		return nil
	}
	return s.commit(ctx, who, g, action, m.Target, rules)
}

func (s *Service) commit(ctx context.Context, who Mutation, g *group, action, target string, rules []sandbox.Mount) error {
	if err := g.publish(ctx, rules); err != nil {
		return err
	}
	if err := s.db.Save(ctx, who.Actor, who.Request, g.name, action, target, rules); err != nil {
		return errors.Join(err, g.publish(context.WithoutCancel(ctx), g.rules))
	}
	g.rules = rules
	return nil
}
func (s *Service) budget(ctx context.Context, who Mutation) (int64, func(), error) {
	limit := s.maxUpload
	if who.Limit > 0 {
		limit = who.Limit
	}
	if s.gateway == nil {
		return limit, func() {}, nil
	}
	if err := s.gateway.CheckAllocation(s.root); err != nil {
		return 0, nil, err
	}
	permit, err := s.gateway.AcquireFor(ctx, "shared:"+who.Group, "")
	if err != nil {
		return 0, nil, err
	}
	return permit.Budget.Upload(limit), permit.Release, nil
}

func (s *Service) Upload(ctx context.Context, who Mutation, rel string, reader io.Reader, create bool) error {
	if err := checkName(rel); err != nil {
		return err
	}
	g, err := s.get(who.Group)
	if err != nil {
		return err
	}
	limit, release, err := s.budget(ctx, who)
	if err != nil {
		return err
	}
	defer release()
	// Receive independently of publication so large uploads can overlap.
	f, err := os.CreateTemp(filepath.Dir(g.private), "upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = io.Copy(f, io.LimitReader(reader, limit+1))
	if err = errors.Join(err, f.Close(), ctx.Err()); err != nil {
		return err
	}
	st, err := os.Stat(f.Name())
	if err != nil {
		return err
	}
	if st.Size() > limit {
		return sandbox.TooLarge("shared file exceeds upload limit")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := workspace.PublishStaged(g.private, rel, f.Name(), create); err != nil {
		return err
	}
	return s.commit(ctx, who, g, "shared.upload", rel, g.rules)
}

func (s *Service) Manage(ctx context.Context, who Mutation, op sandbox.FileOperation) (sandbox.FileResults, error) {
	var out sandbox.FileResults
	if len(op.Paths) == 0 {
		return out, sandbox.BadRequest("missing shared path")
	}
	for _, name := range op.Paths {
		if err := checkName(name); err != nil {
			return out, err
		}
	}
	if op.Destination != "" {
		if err := checkName(op.Destination); err != nil {
			return out, err
		}
	}
	g, err := s.get(who.Group)
	if err != nil {
		return out, err
	}
	limit, release, err := s.budget(ctx, who)
	if err != nil {
		return out, err
	}
	defer release()
	g.mu.Lock()
	defer g.mu.Unlock()
	switch op.Action {
	case "ensure_dir", "extract":
		if len(op.Paths) != 1 {
			return out, sandbox.BadRequest("expected one path")
		}
		if op.Action == "ensure_dir" {
			if op.Destination != "" {
				return out, sandbox.BadRequest("unexpected destination")
			}
			err = workspace.MakeDirs(g.private, op.Paths[0])
		} else {
			err = extract(ctx, g.private, op.Paths[0], op.Destination, limit)
		}
		if err != nil {
			return out, err
		}
		out.Results = []sandbox.FileOutcome{{Path: op.Paths[0]}}
	default:
		if op.Action == "delete" || op.Action == "rename" || op.Action == "move" {
			for _, rel := range op.Paths {
				for _, mount := range g.rules {
					if mount.Source == rel || strings.HasPrefix(mount.Source, rel+"/") {
						return out, sandbox.Conflict("mount_in_use", "remove the mount before modifying its source directory")
					}
				}
			}
		}
		out.Results, err = workspace.Manage(g.private, op, limit)
		if err != nil {
			return out, err
		}
	}
	return out, s.commit(ctx, who, g, "shared."+op.Action, op.Paths[0], g.rules)
}

// BindRoot stays stable across revisions and contains only published data.
func (s *Service) BindRoot(name string) (string, error) {
	if name == "" {
		name = "default"
	}
	g, err := s.get(name)
	if err != nil {
		return "", err
	}
	return g.public, nil
}

// Admin requests share a lifecycle pin. Uploads still overlap and the data
// plane never takes this lock. A group cannot be recycled during a transfer.
func (s *Service) Pin(name string) (func(), error) {
	g, err := s.get(name)
	if err != nil {
		return nil, err
	}
	g.lifecycle.RLock()
	return g.lifecycle.RUnlock, nil
}

func (s *Service) BeginDelete(name string) (func(), error) {
	g, err := s.get(name)
	if err != nil {
		return nil, err
	}
	if !g.lifecycle.TryLock() {
		return nil, sandbox.Conflict("shared_busy", "group file management is in progress")
	}
	if err := s.CheckEmpty(name); err != nil {
		g.lifecycle.Unlock()
		return nil, err
	}
	return g.lifecycle.Unlock, nil
}

// CheckEmpty prevents reuse of private files when a group name is recycled.
func (s *Service) CheckEmpty(name string) error {
	g, err := s.get(name)
	if err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	entries, err := workspace.Browse(g.private, "", 0)
	if err != nil {
		return err
	}
	if len(entries.Entries) > 0 || len(g.rules) > 0 {
		return sandbox.Conflict("shared_in_use", "remove group mounts and shared files before deleting the group")
	}
	return nil
}

func (s *Service) ReadPermit(ctx context.Context, name string) (func(), error) {
	if s.gateway == nil {
		return func() {}, nil
	}
	permit, err := s.gateway.AcquireFor(ctx, "shared:"+name, "")
	if err != nil {
		return nil, err
	}
	return permit.Release, nil
}

func (s *Service) Text(ctx context.Context, who Mutation, name string, content *string) (string, error) {
	if err := checkName(name); err != nil {
		return "", err
	}
	g, err := s.get(who.Group)
	if err != nil {
		return "", err
	}
	if content == nil {
		release, err := s.ReadPermit(ctx, who.Group)
		if err != nil {
			return "", err
		}
		defer release()
		data, err := workspace.EditorText(g.private, name, nil, 1<<20)
		return string(data), err
	}
	limit, release, err := s.budget(ctx, who)
	if err != nil {
		return "", err
	}
	defer release()
	g.mu.Lock()
	defer g.mu.Unlock()
	data := []byte(*content)
	if _, err := workspace.EditorText(g.private, name, &data, min(limit, 1<<20)); err != nil {
		return "", err
	}
	return "", s.commit(ctx, who, g, "shared.edit", name, g.rules)
}

func (s *Service) HasMounts(name string) bool { v, _ := s.View(name); return len(v.Targets) > 0 }
