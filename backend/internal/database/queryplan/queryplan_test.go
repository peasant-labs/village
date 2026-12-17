package queryplan

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// importPath is this package's import path.
const importPath = "github.com/peasant-labs/village/backend/internal/database/queryplan"

// TestNoProductionFileImportsQueryPlan holds this package to test support: a
// Go file of the backend module that is not a test must not import it.
func TestNoProductionFileImportsQueryPlan(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			if value, _ := strconv.Unquote(spec.Path.Value); value == importPath {
				t.Errorf("%s imports %s, which is test support for the plan tests; read plans in a _test.go file only", path, importPath)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk the backend module from %s: %v", root, err)
	}
}
