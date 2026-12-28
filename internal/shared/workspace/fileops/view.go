package fileops

import (
	"errors"
	"io/fs"
	"slices"

	"github.com/xy200303/runbox/internal/shared/workspace"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func (p *Pool) View(dir string) (workspace.View, error) {
	if p.ResolveView == nil {
		return workspace.View{}, nil
	}
	return p.ResolveView(dir)
}

func (r Request) checkMount() error {
	reserved := workspace.Reserved(r.Path) || slices.ContainsFunc(r.Paths, workspace.Reserved)
	if op := r.Operation; op != nil {
		reserved = reserved || slices.ContainsFunc(op.Paths, workspace.Reserved) || workspace.Reserved(op.Destination)
	}
	if reserved {
		return sandbox.Forbidden("reserved workspace metadata")
	}
	if len(r.View.Targets) == 0 {
		return nil
	}
	switch r.Op {
	case Put, ChangeText, Remove:
		return r.View.AllowWrite(r.Path)
	case EditorText:
		if r.Content != nil {
			return r.View.AllowWrite(r.Path)
		}
	case Manage:
		if r.Operation != nil {
			return r.View.CheckOperation(*r.Operation)
		}
	}
	return nil
}

func (r Request) decorate(result *Result, err error) error {
	v := r.View
	if len(v.Targets) == 0 {
		return err
	}
	if r.Op == List && errors.Is(err, fs.ErrNotExist) && v.Protected(r.Path) && !v.Contains(r.Path) {
		err = nil
	}
	if err != nil {
		return err
	}
	if r.Op == List {
		result.Entries = v.Entries(r.Path, result.Entries, true)
	}
	return nil
}
