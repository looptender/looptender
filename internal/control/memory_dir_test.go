//go:build unix

package control

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestObserveMemoryDirTable(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	memDir := filepath.Join(root, "project-memory", "example-proj")
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		t.Fatal(err)
	}
	regularFile := filepath.Join(root, "plain.md")
	if err := os.WriteFile(regularFile, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	symDir := filepath.Join(root, "sym-mem")
	if err := os.Symlink(memDir, symDir); err != nil {
		t.Fatal(err)
	}
	repoDir := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(repoDir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	inRepo := filepath.Join(repoDir, "memory")
	if err := os.MkdirAll(inRepo, 0o700); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(root, "loop-state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, FileName), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	inState := filepath.Join(stateDir, "mem")
	if err := os.MkdirAll(inState, 0o700); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name      string
		path      string
		wantState string
		wantSub   string
	}{
		{"present", memDir, MemoryDirPresent, ""},
		{"missing", filepath.Join(root, "absent-dir"), MemoryDirMissing, ""},
		{"regular file", regularFile, MemoryDirUnsupported, "not a directory"},
		{"symlink dir", symDir, MemoryDirUnsupported, "symbolic link"},
		{"inside git worktree", inRepo, MemoryDirUnsupported, "Git worktree"},
		{"inside loop state dir", inState, MemoryDirUnsupported, "state directory"},
		{"relative", "memory/example", MemoryDirUnsupported, "absolute"},
		{"newline", filepath.Join(root, "bad\ndir"), MemoryDirUnsupported, "graphic"},
	} {
		o := ObserveMemoryDir(tc.path)
		if o.State != tc.wantState || (tc.wantSub != "" && !strings.Contains(o.Reason, tc.wantSub)) {
			t.Errorf("%s: got (%q, %q), want (%q, contains %q)", tc.name, o.State, o.Reason, tc.wantState, tc.wantSub)
		}
	}
}

func TestMemoryDirRoundTripAndClearLeavesDirIntact(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	memDir := filepath.Join(root, "memory-example")
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	now := time.Date(2030, 5, 1, 10, 0, 0, 0, time.UTC)
	o := ObserveMemoryDir(memDir)
	if o.State != MemoryDirPresent {
		t.Fatalf("unexpected observation: %+v", o)
	}
	if err := SaveMemoryDir(stateDir, MemoryDir{Path: memDir, By: "person", NamedAt: now, Baseline: o.Stamp}); err != nil {
		t.Fatal(err)
	}
	got, err := LoadMemoryDir(stateDir)
	if err != nil || got == nil || got.Path != memDir || got.Version != 1 {
		t.Fatalf("load mismatch: %+v %v", got, err)
	}
	if err := ClearMemoryDir(stateDir); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadMemoryDir(stateDir); got != nil || err != nil {
		t.Fatalf("expected nil after clear: %+v %v", got, err)
	}
	if _, err := os.Stat(memDir); err != nil {
		t.Fatalf("ClearMemoryDir must never remove the directory itself: %v", err)
	}
}

// Static AST proof: ObserveMemoryDir and its helpers never open, read, or list
// files inside the referenced memory directory.
func TestMemoryDirObservationNeverOpensFiles(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "memory_dir.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	forbidden := map[string]bool{
		"Open": true, "OpenFile": true, "ReadFile": true, "ReadDir": true,
		"Walk": true, "WalkDir": true, "ReadAll": true, "OpenRecord": true,
	}
	checked := 0
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if fn.Name.Name != "ObserveMemoryDir" && fn.Name.Name != "resolvedMemoryParent" && fn.Name.Name != "forbiddenMemoryFolder" {
			continue
		}
		checked++
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && forbidden[sel.Sel.Name] {
				t.Errorf("%s calls forbidden IO method %s", fn.Name.Name, sel.Sel.Name)
			}
			return true
		})
	}
	if checked != 3 {
		t.Fatalf("expected to inspect 3 observation functions, inspected %d", checked)
	}
}

// LoadMemoryDir, which yields the path, is called only from the checked files.
func TestMemoryDirLoadedOnlyInCheckedFiles(t *testing.T) {
	root := filepath.Join("..", "..")
	allowed := map[string]bool{}
	for _, rel := range []string{
		"memory_dir.go",
		filepath.Join("..", "prompt", "prompt.go"),
		filepath.Join("..", "..", "cmd", "looptender", "memory_dir.go"),
		filepath.Join("..", "..", "cmd", "looptender", "init_memory_dir.go"),
	} {
		p, _ := filepath.Abs(rel)
		allowed[p] = true
	}
	var found []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".git") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(b), "LoadMemoryDir(") {
			return nil
		}
		if abs, _ := filepath.Abs(path); !allowed[abs] {
			found = append(found, path)
		}
		return nil
	})
	if len(found) != 0 {
		t.Fatalf("LoadMemoryDir called outside the checked files: %v", found)
	}
}
