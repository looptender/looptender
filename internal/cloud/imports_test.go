package cloud

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

var allowedModuleImports = map[string]bool{"github.com/looptender/looptender/schema": true}

func forbiddenImports(t *testing.T, name, src string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	var bad []string
	for _, imp := range f.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		first, _, _ := strings.Cut(path, "/")
		if !strings.Contains(first, ".") {
			continue
		}
		if !allowedModuleImports[path] {
			bad = append(bad, path)
		}
	}
	return bad
}

func TestPackageHasNoPathToSupervision(t *testing.T) {
	control := "package cloud\nimport (\n\t\"os\"\n\t\"github.com/looptender/looptender/internal/control\"\n)\n"
	if got := forbiddenImports(t, "control.go", control); len(got) != 1 {
		t.Fatalf("control: an import of internal/control must be flagged, got %v", got)
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if bad := forbiddenImports(t, name, string(src)); len(bad) > 0 {
			t.Errorf("%s imports %v; the cloud client may import only the standard library and the public schema", name, bad)
		}
		checked++
	}
	if checked < 5 {
		t.Fatalf("checked only %d files", checked)
	}
}
