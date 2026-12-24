package all

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	notify "github.com/styxworks/hermes"
)

const (
	modulePath    = "github.com/styxworks/hermes"
	regconfigPath = modulePath + "/providers/internal/regconfig"
)

type registration struct {
	call *ast.CallExpr
	file *ast.File
}

// registrations returns the notify.Register calls in the non-test files of each
// directory under providers/, keyed by import path. Nested modules are skipped.
func registrations(t *testing.T) map[string][]registration {
	t.Helper()
	const root = ".."
	found := map[string][]registration{}
	err := filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if file == root {
				return nil
			}
			if name := d.Name(); strings.HasPrefix(name, ".") || name == "testdata" || name == "vendor" {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(file, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			return nil
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			return err
		}
		root := importName(parsed, modulePath, "notify")
		if root == "" {
			return nil
		}
		rel, err := filepath.Rel("..", filepath.Dir(file))
		if err != nil {
			return err
		}
		pkg := path.Join(modulePath, "providers", filepath.ToSlash(rel))
		ast.Inspect(parsed, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok && isSelector(call.Fun, root, "Register") {
				found[pkg] = append(found[pkg], registration{call, parsed})
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// importName returns the name under which file imports importPath, or "".
func importName(file *ast.File, importPath, packageName string) string {
	for _, spec := range file.Imports {
		if p, err := strconv.Unquote(spec.Path.Value); err == nil && p == importPath {
			if spec.Name != nil {
				return spec.Name.Name
			}
			return packageName
		}
	}
	return ""
}

func isSelector(e ast.Expr, pkg, name string) bool {
	s, ok := e.(*ast.SelectorExpr)
	if !ok || pkg == "" || s.Sel.Name != name {
		return false
	}
	x, ok := s.X.(*ast.Ident)
	return ok && x.Name == pkg
}

func stringLiteral(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

// configKeys returns the keys a factory reads. The config parameter may appear
// only in the forms read here, so that no key is read unseen.
func configKeys(t *testing.T, factory *ast.FuncLit, regconfig string) (keys []string, checks map[string]int) {
	t.Helper()
	params := factory.Type.Params.List
	if len(params) != 1 || len(params[0].Names) != 1 {
		t.Fatal("the factory must name its one parameter")
	}
	config := params[0].Names[0].Name

	isConfig := func(e ast.Expr) bool {
		id, ok := e.(*ast.Ident)
		return ok && id.Name == config
	}
	allowed := map[ast.Expr]bool{}
	checks = map[string]int{}
	read := map[string]bool{}
	allow := func(use, key ast.Expr) {
		if s, ok := stringLiteral(key); ok && isConfig(use) {
			allowed[use] = true
			read[s] = true
		}
	}
	ast.Inspect(factory.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.IndexExpr:
			allow(n.X, n.Index)
		case *ast.CallExpr:
			s, ok := n.Fun.(*ast.SelectorExpr)
			if !ok || !isSelector(n.Fun, regconfig, s.Sel.Name) || len(n.Args) != 2 {
				return true
			}
			switch name := s.Sel.Name; {
			case strings.HasSuffix(name, "Field"):
				allow(n.Args[0], n.Args[1])
			case name == "CheckFormerKeys" || name == "CheckTypes":
				if d, ok := n.Args[0].(*ast.Ident); ok && d.Name == "description" && isConfig(n.Args[1]) {
					allowed[n.Args[1]] = true
					checks[name]++
				}
			}
		}
		return true
	})
	ast.Inspect(factory.Body, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == config && !allowed[id] {
			t.Errorf("%s: %s is used in a way that hides which keys are read", regconfig, config)
		}
		return true
	})
	return slices.Sorted(maps.Keys(read)), checks
}

// The keys each factory reads are the described keys, no more and no less.
func TestFactoriesReadTheDescribedKeys(t *testing.T) {
	var names []string
	for pkg, calls := range registrations(t) {
		name := path.Base(pkg)
		names = append(names, name)
		t.Run(name, func(t *testing.T) {
			if len(calls) != 1 {
				t.Fatalf("%d notify.Register calls", len(calls))
			}
			args := calls[0].call.Args
			if got, _ := stringLiteral(args[0]); got != name {
				t.Errorf("registers %q", got)
			}
			factory, ok := args[1].(*ast.FuncLit)
			if !ok {
				t.Fatal("the factory must be a function literal")
			}
			keys, checks := configKeys(t, factory, importName(calls[0].file, regconfigPath, "regconfig"))
			if want := keysOf(describe(t, name).Settings); !slices.Equal(keys, want) {
				t.Errorf("reads     %v\ndescribes %v", keys, want)
			}
			for _, check := range []string{"CheckFormerKeys", "CheckTypes"} {
				if checks[check] != 1 {
					t.Errorf("%d calls of regconfig.%s(description, config), want 1", checks[check], check)
				}
			}
		})
	}
	slices.Sort(names)
	if !slices.Equal(names, notify.RegisteredTypes()) {
		t.Errorf("registering packages %v, registered types %v", names, notify.RegisteredTypes())
	}
}

// A provider package that registers itself is part of this package.
func TestEveryRegisteringPackageIsImported(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "all.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	found := registrations(t)
	if len(found) == 0 {
		t.Fatal("found no registering package")
	}
	for pkg := range found {
		if importName(file, pkg, "_") != "_" {
			t.Errorf("all.go does not blank-import %s", pkg)
		}
	}
}
