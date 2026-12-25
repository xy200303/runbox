package workspace

import (
	"os"
	"strings"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

// Reject links even if they currently point back inside the same workspace.
func resolvedPath(dir, rel string) (string, error) {
	if rel == "." {
		return rel, nil
	}
	if _, err := sandbox.NormalizeRel(rel); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	f, err := openChild(root, rel, nonblock|os.O_RDONLY)
	if err != nil {
		return "", err
	}
	f.Close()
	return rel, nil
}

func fileParent(dir, rel string, create bool) (*os.Root, string, error) {
	clean, err := sandbox.NormalizeRel(rel)
	if err != nil {
		return nil, "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, "", err
	}
	parts := strings.Split(clean, "/")
	for _, part := range parts[:len(parts)-1] {
		child, e := childDir(root, part)
		if create && os.IsNotExist(e) {
			e = root.Mkdir(part, 0750)
			if e == nil || os.IsExist(e) {
				child, e = childDir(root, part)
			}
		}
		root.Close()
		if e != nil {
			return nil, "", e
		}
		root = child
	}
	return root, parts[len(parts)-1], nil
}
