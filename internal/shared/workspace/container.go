package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"

	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

const ContainerShare = "/runbox/shared"

func ContainerView(string) (View, error) {
	base := filepath.Join(ContainerShare, "live")
	index, err := os.ReadFile(filepath.Join(base, ViewIndex))
	if os.IsNotExist(err) {
		return View{}, nil
	}
	if err != nil {
		return View{}, err
	}
	v := View{Root: base}
	if err = json.Unmarshal(index, &v.Targets); err != nil {
		return View{}, err
	}
	if !slices.IsSorted(v.Targets) {
		return View{}, sandbox.BadRequest("invalid shared folder index")
	}
	for _, t := range v.Targets {
		if _, err = sandbox.NormalizeRel(t); err != nil {
			return View{}, err
		}
	}
	return v, nil
}
