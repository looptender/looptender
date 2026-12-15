package main

import (
	"bytes"
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func projectNameRun(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(context.Background(), append([]string{"project", "name"}, args...), &out, &errb)
	return code, out.String(), errb.String()
}

func TestProjectNameCommand(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := projectNamesDir
	t.Cleanup(func() { projectNamesDir = old })
	store := filepath.Join(root, "store")
	projectNamesDir = func() (string, error) { return store, nil }
	project := filepath.Join(root, "example-notes")
	if err := os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := projectNameRun("show", "--project", project); code != 0 || !strings.Contains(out, "No name is kept for this folder") {
		t.Fatalf("show empty: %d %s", code, out)
	}
	if code, out, errOut := projectNameRun("set", "--project", project, "--name", "Example Notes"); code != 0 || !strings.Contains(out, "This folder's name is now Example Notes") {
		t.Fatalf("set: %d %s %s", code, out, errOut)
	}
	if got := rememberedProjectName(project); got != "Example Notes" {
		t.Fatalf("remembered %q", got)
	}
	code, out, _ := projectNameRun("show", "--project", project, "--json")
	var rep struct {
		SchemaVersion int     `json:"schemaVersion"`
		Name          *string `json:"name"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &rep) != nil || rep.Name == nil || *rep.Name != "Example Notes" || strings.Contains(out, project) {
		t.Fatalf("show json: %d %s", code, out)
	}
	if code, out, _ := projectNameRun("forget", "--project", project); code != 0 || !strings.Contains(out, "was removed") {
		t.Fatalf("forget: %d %s", code, out)
	}
	if got := rememberedProjectName(project); got != "" {
		t.Fatalf("still remembered %q", got)
	}
	for _, args := range [][]string{{}, {"set", "--project", project}, {"show", "--name", "Example"}, {"forget", "--json"}, {"rename"}, {"show", "extra"}} {
		if code, _, _ := projectNameRun(args...); code != exitUsage {
			t.Fatalf("%v: %d", args, code)
		}
	}
	if code, _, errOut := projectNameRun("set", "--project", filepath.Join(root, "missing"), "--name", "Example"); code != exitFailed || !strings.Contains(errOut, "existing folder") {
		t.Fatalf("missing folder: %d %s", code, errOut)
	}
	if err := os.WriteFile(filepath.Join(store, "project-names.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := projectNameRun("show", "--project", project); code != exitFailed || !strings.Contains(errOut, "cannot be read") || strings.Contains(errOut, store) {
		t.Fatalf("unreadable: %d %s", code, errOut)
	}
	if got := rememberedProjectName(project); got != "" {
		t.Fatalf("an unreadable record proposed %q", got)
	}
}

func TestProjectSpellingsStayOnTheDevice(t *testing.T) {
	allowed := map[string]bool{
		"cmd/looptender/project_name.go":              true,
		"cmd/looptender/studio_coordinator_launch.go": true,
		"cmd/looptender/project_agreement.go":         true,
	}
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".git" || d.Name() == "testdata") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(rel, "internal/projectnames/") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range file.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); p == "github.com/looptender/looptender/internal/projectnames" && !allowed[rel] {
				t.Errorf("%s imports the project spellings", rel)
			}
		}
		full, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(full, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && (id.Name == "rememberedProjectName" || id.Name == "projectNameCommand") && !allowed[rel] {
				t.Errorf("%s uses %s", rel, id.Name)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
