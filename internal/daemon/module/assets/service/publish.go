package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/xy200303/runbox/internal/daemon/module/assets/contract"
	"github.com/xy200303/runbox/internal/shared/workspace"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func digest(m contract.Manifest) string {
	b, _ := json.Marshal(m)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (g *group) publish(ctx context.Context, rules []sandbox.Mount) error {
	m := contract.Manifest{Group: g.name}
	sources := map[string]string{}
	for _, rule := range rules {
		if rule.Disabled {
			continue
		}
		if err := normalize(&rule, rules); err != nil {
			return err
		}
		if _, err := workspace.Browse(g.private, rule.Source, 0); err != nil {
			return err
		}
		if rule.Mode == sandbox.MountDirectory {
			sources[rule.Target] = rule.Source
		} else {
			entries, err := workspace.List(g.private, rule.Source)
			if err != nil {
				return err
			}
			for _, e := range entries {
				if e.IsDir {
					sources[path.Join(rule.Target, e.Name)] = e.Path
				}
			}
		}
	}
	m.Targets = slices.Sorted(maps.Keys(sources))
	files := map[string]string{}
	for _, target := range m.Targets {
		src := filepath.Join(g.private, filepath.FromSlash(sources[target]))
		err := filepath.WalkDir(src, func(curr string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			rel, err := filepath.Rel(src, curr)
			if err != nil {
				return err
			}
			name := path.Join(target, filepath.ToSlash(rel))
			if err := checkName(name); err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			item := contract.Entry{Path: name}
			if !info.IsDir() {
				if !info.Mode().IsRegular() {
					return sandbox.BadRequest("only files and directories may be shared")
				}
				f, err := workspace.OpenRegular(g.private, path.Join(sources[target], filepath.ToSlash(rel)))
				if err != nil {
					return err
				}
				h := sha256.New()
				n, err := io.Copy(h, f)
				if err = errors.Join(err, f.Close()); err != nil {
					return err
				}
				item.Size = n
				item.Digest = hex.EncodeToString(h.Sum(nil))
				item.Executable = info.Mode().Perm()&0111 != 0
				files[item.Digest] = curr
			}
			m.Entries = append(m.Entries, item)
			return nil
		})
		if err != nil {
			return err
		}
	}
	return g.install(ctx, m, func(e contract.Entry) (io.ReadCloser, error) { return os.Open(files[e.Digest]) })
}

// Staging is invisible to workspace clients. Identical content is linked from
// the old snapshot, which is retired immediately after the directory switch.
func (g *group) install(ctx context.Context, m contract.Manifest, open func(contract.Entry) (io.ReadCloser, error)) error {
	revision := digest(m)
	prev := g.current.Load()
	if prev != nil && prev.digest == revision {
		return nil
	}
	live := filepath.Join(g.public, "live")
	view := workspace.View{Root: live, GID: g.gid, Targets: m.Targets}
	if len(m.Targets) == 0 {
		if err := os.RemoveAll(live); err != nil {
			return err
		}
		g.current.Store(nil)
		return nil
	}
	reusable := map[string]contract.Entry{}
	if prev != nil {
		for _, e := range prev.manifest.Entries {
			if e.Digest != "" {
				reusable[e.Path] = e
			}
		}
	}
	tmp, err := os.MkdirTemp(filepath.Dir(g.private), "publish-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err = os.Chmod(tmp, 0755); err != nil {
		return err
	}
	for _, t := range m.Targets {
		if err = checkName(t); err != nil {
			return err
		}
	}
	for _, e := range m.Entries {
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = checkName(e.Path); err != nil {
			return err
		}
		if !view.Contains(e.Path) {
			return sandbox.BadRequest("unmounted shared entry")
		}
		dest := filepath.Join(tmp, filepath.FromSlash(e.Path))
		if e.Digest == "" {
			if err = os.MkdirAll(dest, 0755); err != nil {
				return err
			}
			continue
		}
		if old, ok := reusable[e.Path]; ok && old == e && os.Link(view.Source(e.Path), dest) == nil {
			continue
		}
		if err = writeAsset(dest, e, open); err != nil {
			return err
		}
	}
	for _, t := range m.Targets {
		st, e := os.Stat(filepath.Join(tmp, filepath.FromSlash(t)))
		if e != nil || !st.IsDir() {
			return sandbox.BadRequest("invalid shared directory manifest")
		}
	}
	index, err := json.Marshal(m.Targets)
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(tmp, workspace.ViewIndex), index, 0444); err != nil {
		return err
	}
	if err = switchTree(tmp, live); err != nil {
		return err
	}
	g.current.Store(&publication{manifest: m, digest: revision, view: view})
	return nil
}

func writeAsset(dest string, e contract.Entry, open func(contract.Entry) (io.ReadCloser, error)) error {
	if len(e.Digest) != 64 || e.Size < 0 {
		return sandbox.BadRequest("invalid shared file")
	}
	in, err := open(e)
	if err != nil {
		return err
	}
	defer in.Close()
	mode := os.FileMode(0444)
	if e.Executable {
		mode = 0555
	}
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(in, e.Size+1))
	if err = errors.Join(err, out.Close()); err != nil {
		return err
	}
	if n != e.Size || hex.EncodeToString(h.Sum(nil)) != e.Digest {
		return errors.New("shared file checksum mismatch")
	}
	return nil
}

func (s *Service) Revisions() map[string]string {
	out := map[string]string{}
	s.groups.Range(func(k, v any) bool {
		if p := v.(*group).current.Load(); p != nil {
			out[k.(string)] = p.digest
		}
		return true
	})
	return out
}
func (s *Service) Manifest(name, revision string) (contract.Manifest, error) {
	if value, ok := s.groups.Load(name); ok {
		if p := value.(*group).current.Load(); p != nil && p.digest == revision {
			return p.manifest, nil
		}
	}
	return contract.Manifest{}, sandbox.NotFound("shared publication not found")
}
func (s *Service) OpenFile(group, revision, hash string) (io.ReadCloser, error) {
	m, err := s.Manifest(group, revision)
	if err != nil {
		return nil, err
	}
	for _, e := range m.Entries {
		if e.Digest == hash && hash != "" {
			v, err := s.View(group)
			if err != nil {
				return nil, err
			}
			return workspace.OpenRegular(v.Root, e.Path)
		}
	}
	return nil, sandbox.NotFound("shared file not found")
}
func (s *Service) Expect(want map[string]string) { s.expected.Store(&want) }
func (s *Service) Replicate(ctx context.Context, want map[string]string, fetch contract.Fetch) error {
	actual := s.Revisions()
	var failed []error
	for name, rev := range want {
		if actual[name] == rev {
			continue
		}
		g, err := s.get(name)
		if err == nil {
			err = g.replicate(ctx, rev, fetch)
		}
		if err != nil {
			failed = append(failed, err)
		}
	}
	for name := range actual {
		if _, ok := want[name]; !ok {
			g, _ := s.get(name)
			if err := g.install(ctx, contract.Manifest{Group: name}, nil); err != nil {
				failed = append(failed, err)
			}
		}
	}
	return errors.Join(failed...)
}
func (g *group) replicate(ctx context.Context, rev string, fetch contract.Fetch) error {
	in, err := fetch(ctx, g.name, rev, "")
	if err != nil {
		return err
	}
	defer in.Close()
	var m contract.Manifest
	if err := json.NewDecoder(in).Decode(&m); err != nil {
		return err
	}
	if m.Group != g.name || digest(m) != rev || !sort.StringsAreSorted(m.Targets) || strings.TrimSpace(rev) == "" {
		return errors.New("invalid group publication")
	}
	return g.install(ctx, m, func(e contract.Entry) (io.ReadCloser, error) { return fetch(ctx, g.name, rev, e.Digest) })
}
