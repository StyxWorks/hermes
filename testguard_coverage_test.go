package notify_test

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every directory holding tests must run them under testguard.
func TestEveryTestPackageUsesTestguard(t *testing.T) {
	guarded := map[string]bool{}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != "." && (strings.HasPrefix(name, ".") || name == "testdata" || name == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		dir := filepath.Dir(path)
		guarded[dir] = guarded[dir] || bytes.Contains(src, []byte("\ttestguard.Run(m)\n"))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for dir, ok := range guarded {
		if !ok {
			t.Errorf("%s: add a TestMain that calls testguard.Run(m)", dir)
		}
	}
}
