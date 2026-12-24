package notify_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "github.com/styxworks/hermes"

// The root module imports only the standard library and itself, so that a host
// never pulls in third-party code. A feature that needs a library is a nested
// module, which this module must not import either.
func TestRootModuleHasNoThirdPartyImports(t *testing.T) {
	imports := map[string][]string{} // import path to the files that import it
	var nested []string
	fset := token.NewFileSet()

	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == "." {
				return nil
			}
			if name := d.Name(); strings.HasPrefix(name, ".") || name == "testdata" || name == "vendor" {
				return filepath.SkipDir
			}
			switch _, err := os.Stat(filepath.Join(path, "go.mod")); {
			case err == nil:
				nested = append(nested, modulePath+"/"+filepath.ToSlash(path))
				return filepath.SkipDir
			case !os.IsNotExist(err):
				return err
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		// The parser ignores build constraints, so tagged files are checked too.
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			imports[imported] = append(imports[imported], path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(imports) == 0 {
		t.Fatal("found no imports to check")
	}

	within := func(path, root string) bool {
		return path == root || strings.HasPrefix(path, root+"/")
	}
	for imported, files := range imports {
		// Only standard library paths have no dot in their first element.
		first, _, _ := strings.Cut(imported, "/")
		allowed := !strings.Contains(first, ".") || within(imported, modulePath)
		for _, module := range nested {
			allowed = allowed && !within(imported, module)
		}
		if !allowed {
			t.Errorf("%s: imported by %s: the root module uses only the standard library and itself",
				imported, strings.Join(files, ", "))
		}
	}
}
