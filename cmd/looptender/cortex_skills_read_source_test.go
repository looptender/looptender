package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

func TestSkillScannerReachesTheFilesystemOnlyThroughSkillSys(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "cortex_skills_read_unix.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	banned := map[string]map[string]bool{
		"unix": {"Open": true, "Openat": true, "Openat2": true, "Fstatat": true, "Stat": true, "Lstat": true, "Readlink": true, "Readlinkat": true, "Access": true, "Faccessat": true, "Getdents": true},
		"os":   {"Open": true, "OpenFile": true, "OpenRoot": true, "Stat": true, "Lstat": true, "Readlink": true, "ReadDir": true, "ReadFile": true, "DirFS": true},
	}
	ast.Inspect(file, func(n ast.Node) bool {
		if spec, ok := n.(*ast.ValueSpec); ok && len(spec.Names) == 1 && spec.Names[0].Name == "nativeSkillSys" {
			return false
		}
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); ok && banned[pkg.Name][sel.Sel.Name] {
			t.Errorf("cortex_skills_read_unix.go uses %s.%s outside nativeSkillSys", pkg.Name, sel.Sel.Name)
		}
		return true
	})
}
