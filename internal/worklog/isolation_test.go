package worklog

import (
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSupervisionPackagesNeverImportWorklog(t *testing.T) {
	fset := token.NewFileSet()
	for _, rel := range []string{"../decide", "../supervise"} {
		entries, err := os.ReadDir(rel)
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			full := filepath.Join(rel, name)
			f, err := parser.ParseFile(fset, full, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatalf("parse %s: %v", full, err)
			}
			for _, imp := range f.Imports {
				if strings.Contains(imp.Path.Value, "/internal/worklog") {
					t.Errorf("%s imports %s; supervision must never read the canonical event log", full, imp.Path.Value)
				}
			}
		}
	}
	out, err := exec.Command("go", "list", "-f", `{{join .Deps "\n"}}`, "../decide", "../supervise").CombinedOutput()
	if err != nil {
		t.Fatalf("go list deps: %v: %s", err, out)
	}
	for _, dep := range strings.Split(string(out), "\n") {
		if strings.Contains(strings.TrimSpace(dep), "/internal/worklog") {
			t.Errorf("supervision package transitively depends on %s", dep)
		}
	}
}
