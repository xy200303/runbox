//go:build linux

package workspace

import (
	"encoding/json"
	"errors"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"syscall"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// Only the privileged initializer can create these links. The sticky bit on
// each root-owned ancestor protects names while the workspace GID retains rwx.
func ManagedLink(i os.FileInfo) bool { return i.Mode()&os.ModeSymlink != 0 && statUID(i) == 0 }
func guarded(i os.FileInfo, uid int) bool {
	st, ok := i.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0 && st.Gid == uint32(uid) && i.IsDir() && i.Mode()&os.ModeSticky != 0 && i.Mode().Perm() == 0770
}
func guard(root *os.Root, dir string, uid int) error {
	f, err := openChild(root, dir, os.O_RDONLY|nonblock)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if guarded(info, uid) {
		return nil
	}
	if !info.IsDir() || (statUID(info) != uid && !desktopRoot(info)) {
		return ErrOwner
	}
	if err = f.Chown(0, uid); err != nil {
		return err
	}
	if err = f.Chmod(os.ModeSticky | 0770); err != nil {
		_ = f.Chown(uid, uid)
		return err
	}
	return nil
}

var projectMu [128]sync.Mutex

func managedIndex(root *os.Root) (View, error) {
	var old View
	st, err := root.Lstat(viewIndex)
	if os.IsNotExist(err) {
		return old, nil
	}
	if err != nil {
		return old, err
	}
	if statUID(st) != 0 || !st.Mode().IsRegular() {
		return old, sandbox.Conflict("mount_conflict", "workspace contains a reserved mount index")
	}
	f, err := openChild(root, viewIndex, os.O_RDONLY|nonblock)
	if err != nil {
		return old, err
	}
	defer f.Close()
	if err = json.NewDecoder(f).Decode(&old); err != nil {
		return View{}, err
	}
	for _, name := range old.Targets {
		if _, err := sandbox.NormalizeRel(name); err != nil {
			return View{}, err
		}
	}
	return old, nil
}

// Materialize only on first access or when the published layout changes.
// The lock covers the directory update, never the user process or transfer.
func (v View) Project(dir string, uid int) error {
	if uid <= 0 || os.Geteuid() != 0 {
		if len(v.Targets) != 0 {
			return sandbox.Forbidden("read-only mounts require isolated Linux execution")
		}
		return nil
	}
	if len(v.Targets) == 0 {
		if st, err := os.Lstat(dir); err == nil && !guarded(st, uid) {
			return nil
		}
	}
	lock := &projectMu[uid%len(projectMu)]
	lock.Lock()
	defer lock.Unlock()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	old, err := managedIndex(root)
	if err != nil {
		return err
	}
	if v.Root == old.Root && slices.Equal(v.Targets, old.Targets) {
		return nil
	}
	if len(v.Targets) > 0 {
		if err := v.CheckConflicts(dir); err != nil {
			return err
		}
	}
	if err := guard(root, ".", uid); err != nil {
		return err
	}
	// Reserve every destination without following user-controlled symlinks.
	for _, t := range v.Targets {
		if _, err := sandbox.NormalizeRel(t); err != nil {
			return err
		}
		cur := ""
		for _, part := range strings.Split(t, "/") {
			cur = path.Join(cur, part)
			info, err := root.Lstat(cur)
			if cur == t {
				if os.IsNotExist(err) || (err == nil && ManagedLink(info)) {
					break
				}
				return sandbox.Conflict("mount_conflict", "private path conflicts with mount: "+cur)
			}
			if os.IsNotExist(err) {
				if err = root.Mkdir(cur, 0700); err != nil {
					return err
				}
				f, e := openChild(root, cur, os.O_RDONLY|nonblock)
				if e != nil {
					return e
				}
				if e = f.Chown(0, uid); e == nil {
					e = f.Chmod(os.ModeSticky | 0770)
				}
				if e = errors.Join(e, f.Close()); e != nil {
					return e
				}
				continue
			}
			if err != nil || !info.IsDir() {
				return sandbox.Conflict("mount_conflict", "mount parent must be a private directory")
			}
			if err = guard(root, cur, uid); err != nil {
				return err
			}
		}
	}
	for _, t := range old.Targets {
		if old.Root == v.Root && slices.Contains(v.Targets, t) {
			continue
		}
		if st, e := root.Lstat(t); e == nil && ManagedLink(st) {
			if e = root.Remove(t); e != nil {
				return e
			}
		}
	}
	for _, t := range v.Targets {
		if st, e := root.Lstat(t); e == nil && ManagedLink(st) {
			dest, e := root.Readlink(t)
			if e == nil && dest == v.Source(t) {
				continue
			}
			if e = root.Remove(t); e != nil {
				return e
			}
		}
		if err = root.Symlink(v.Source(t), t); err != nil {
			return err
		}
	}
	// Give writable merge directories back when their last mount goes away.
	// Only change ownership on verified, still-open projector directories.
	for _, t := range old.Targets {
		for parent := path.Dir(t); parent != "." && !v.Protected(parent); parent = path.Dir(parent) {
			if err := unguard(root, parent, uid); err != nil {
				return err
			}
		}
	}
	if len(v.Targets) == 0 {
		if err := root.Remove(viewIndex); err != nil && !os.IsNotExist(err) {
			return err
		}
		return unguard(root, ".", uid)
	}
	tmp, err := os.CreateTemp(dir, ".mount-index-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err = errors.Join(json.NewEncoder(tmp).Encode(v), tmp.Close()); err != nil {
		return err
	}
	return root.Rename(path.Base(tmp.Name()), viewIndex)
}
func ManagedMetadata(name string, i os.FileInfo) bool {
	return name == viewIndex && statUID(i) == 0 && i.Mode().IsRegular()
}

// Only Windows Docker Desktop projects host-created directories as root:root.
// Never adopt an existing Linux worker's foreign UID or a symlink.
func desktopRoot(st os.FileInfo) bool {
	return os.Getenv("RUNBOX_DESKTOP_BIND") == "1" && st.IsDir() && statUID(st) == 0 && st.Mode().Perm() == 0777
}

func InitDesktopBind(dir string, uid int) error {
	if uid <= 0 || os.Getenv("RUNBOX_DESKTOP_BIND") != "1" {
		return nil
	}
	st, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !desktopRoot(st) {
		return nil
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(st, info) || !desktopRoot(info) {
		return ErrOwner
	}
	if err := f.Chmod(0700); err != nil {
		return err
	}
	if err := f.Chown(uid, uid); err != nil {
		return err
	}
	return VerifyRoot(dir, uid)
}

func recognizedLink(_, _ string, info os.FileInfo) bool { return ManagedLink(info) }

func unguard(root *os.Root, name string, uid int) error {
	f, err := openChild(root, name, os.O_RDONLY|nonblock)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !guarded(st, uid) {
		return err
	}
	if err = f.Chmod(0700); err != nil {
		return err
	}
	if err = f.Chown(uid, uid); err != nil {
		return errors.Join(err, f.Chmod(os.ModeSticky|0770))
	}
	return nil
}
