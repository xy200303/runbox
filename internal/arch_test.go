package internal_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "github.com/xy200303/runbox"

var sqlStatement = regexp.MustCompile(`(?i)^\s*(select\s+.+\s+from\s+|update\s+\S+\s+set\s+|delete\s+from\s+|insert\s+into\s+|with\s+\w+\s+as\s*\()`)

func daemonDomainLayer(rel string) (domain, layer string) {
	const prefix = "internal/daemon/module/"
	if !strings.HasPrefix(rel, prefix) {
		return "", ""
	}
	parts := strings.Split(strings.TrimPrefix(rel, prefix), "/")
	if len(parts) < 2 {
		return parts[0], ""
	}
	return parts[0], parts[1]
}

func TestArchitectureBoundaries(t *testing.T) {
	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}

	fset := token.NewFileSet()
	walkRoots := []string{"sdk/go", "internal", "cmd"}
	for _, root := range walkRoots {
		absRoot := filepath.Join(repoRoot, filepath.FromSlash(root))
		err := filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			rel, rErr := filepath.Rel(repoRoot, path)
			if rErr != nil {
				return rErr
			}
			rel = filepath.ToSlash(rel)

			file, pErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if pErr != nil {
				t.Fatalf("parse %s: %v", rel, pErr)
			}
			checkTopLevelPartition(t, rel)
			for _, imp := range file.Imports {
				target, _ := strconv.Unquote(imp.Path.Value)
				checkImportBoundary(t, rel, target)
			}

			if domain, layer := daemonDomainLayer(rel); domain != "" {
				fullFile, fErr := parser.ParseFile(fset, path, nil, 0)
				if fErr != nil {
					t.Fatalf("full parse %s: %v", rel, fErr)
				}
				checkDaemonModuleMVC(t, rel, domain, layer, fullFile)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", root, err)
		}
	}
}

func checkTopLevelPartition(t *testing.T, rel string) {
	if !strings.HasPrefix(rel, "internal/") {
		return
	}
	parts := strings.Split(strings.TrimPrefix(rel, "internal/"), "/")
	if len(parts) < 2 {
		t.Errorf("%s: production Go files must live under internal/{shared,cli,executor,daemon}", rel)
		return
	}
	allowed := []string{"shared", "cli", "executor", "daemon"}
	if !slices.Contains(allowed, parts[0]) {
		t.Errorf("%s: unexpected top-level internal partition %q (allowed: %v)", rel, parts[0], allowed)
	}
}

func checkImportBoundary(t *testing.T, rel, target string) {
	switch {
	case strings.HasPrefix(rel, "sdk/go/"):
		for _, forbidden := range []string{
			modulePath + "/internal",
			modulePath + "/cmd",
			modulePath + "/admin",
		} {
			if target == forbidden || strings.HasPrefix(target, forbidden+"/") {
				t.Errorf("%s (public Go SDK) must not import %s", rel, target)
			}
		}

	case strings.HasPrefix(rel, "internal/shared/"):
		for _, forbidden := range []string{
			modulePath + "/internal/cli",
			modulePath + "/internal/executor",
			modulePath + "/internal/daemon",
			modulePath + "/admin",
			"gorm.io/",
			"database/sql",
			"github.com/charmbracelet/",
		} {
			if target == forbidden || strings.HasPrefix(target, forbidden) {
				t.Errorf("%s (shared) must not import %s", rel, target)
			}
		}

	case strings.HasPrefix(rel, "internal/cli/"):
		for _, forbidden := range []string{
			modulePath + "/internal/daemon",
			modulePath + "/internal/executor",
			modulePath + "/admin",
			"github.com/gin-gonic/gin",
			"gorm.io/",
		} {
			if target == forbidden || strings.HasPrefix(target, forbidden) {
				t.Errorf("%s (cli) must not import %s", rel, target)
			}
		}

	case strings.HasPrefix(rel, "internal/executor/"):
		for _, forbidden := range []string{
			modulePath + "/internal/daemon",
			modulePath + "/internal/cli",
			modulePath + "/internal/shared/docker",
			modulePath + "/admin",
			"gorm.io/",
			"database/sql",
			"github.com/redis/",
			"github.com/charmbracelet/",
			"github.com/cilium/ebpf",
		} {
			if target == forbidden || strings.HasPrefix(target, forbidden) {
				t.Errorf("%s (stateless container executor) must not import %s", rel, target)
			}
		}

	case strings.HasPrefix(rel, "internal/daemon/"):
		if target == modulePath+"/internal/cli" || strings.HasPrefix(target, modulePath+"/internal/cli/") {
			t.Errorf("%s (daemon) must not import cli package %s", rel, target)
		}
		if strings.HasPrefix(rel, "internal/daemon/router/") {
			if strings.HasPrefix(target, "gorm.io/") || target == "database/sql" ||
				target == modulePath+"/internal/daemon/infrastructure/database" ||
				(strings.HasPrefix(target, modulePath+"/internal/daemon/module/") && strings.HasSuffix(target, "/model")) {
				t.Errorf("%s (daemon router) must not import persistence layer %s", rel, target)
			}
		}
	}
}

func checkDaemonModuleMVC(t *testing.T, rel, domain, layer string, file *ast.File) {
	allowedLayers := []string{"contract", "dto", "model", "service", "controller", "worker"}
	if !slices.Contains(allowedLayers, layer) {
		t.Errorf("%s: invalid daemon domain layer %q (allowed: %v)", rel, layer, allowedLayers)
		return
	}

	for _, imp := range file.Imports {
		target, _ := strconv.Unquote(imp.Path.Value)
		trimmed := strings.TrimPrefix(target, modulePath+"/")
		otherDomain, otherLayer := daemonDomainLayer(trimmed + "/x.go")
		if otherDomain != "" && otherDomain != domain && otherLayer != "contract" {
			t.Errorf("%s (domain %q) can only depend on %q via contract, got %s", rel, domain, otherDomain, target)
		}
		if forbiddenModuleDep(layer, target, otherDomain == domain, otherLayer) {
			t.Errorf("%s (layer %q) is forbidden from importing %s", rel, layer, target)
		}
	}

	if layer == "model" {
		return
	}
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		val, _ := strconv.Unquote(lit.Value)
		if sqlStatement.MatchString(strings.Join(strings.Fields(val), " ")) {
			t.Errorf("%s: SQL queries belong exclusively in model/, found %q", rel, val)
		}
		return true
	})
}

func forbiddenModuleDep(layer, target string, sameDomain bool, depLayer string) bool {
	if target == "database/sql" ||
		strings.HasPrefix(target, "gorm.io/") ||
		strings.HasPrefix(target, "github.com/glebarez/") ||
		target == modulePath+"/internal/daemon/infrastructure/database" {
		return layer != "model"
	}
	if target == "github.com/gin-gonic/gin" || target == modulePath+"/internal/daemon/middleware" {
		return layer != "controller"
	}
	if !sameDomain || depLayer == "" || layer == depLayer {
		return false
	}
	switch layer {
	case "controller":
		return depLayer != "service" && depLayer != "dto" && depLayer != "contract"
	case "service":
		return depLayer != "contract" && depLayer != "dto"
	case "model", "worker":
		return depLayer != "service" && depLayer != "contract" && depLayer != "dto"
	case "dto":
		return depLayer != "contract"
	case "contract":
		return true
	}
	return false
}
