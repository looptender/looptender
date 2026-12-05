package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

// Guard the real entry placement; package tests do not execute installed loops.
func TestGuardianDispatchBeforeRuntimeSetup(t *testing.T) {
	raw, e := os.ReadFile("main.go")
	if e != nil {
		t.Fatal(e)
	}
	f, e := parser.ParseFile(token.NewFileSet(), "main.go", raw, 0)
	if e != nil {
		t.Fatal(e)
	}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "main" {
			continue
		}
		guard, ok := fn.Body.List[0].(*ast.IfStmt)
		if !ok {
			t.Fatal("guardian must precede runtime setup")
		}
		text := string(raw[guard.Pos()-1 : guard.End()-1])
		for _, need := range []string{`len(os.Args) > 1`, `os.Args[1] == "__shared-paths-guardian"`, `len(os.Args) != 2`, `os.Exit(2)`, `os.Exit(sharedpaths.RunGuardian())`} {
			if !strings.Contains(text, need) {
				t.Fatal("exact guardian entry missing", need)
			}
		}
		if strings.Contains(text, "MaybeRunTurn") || strings.Contains(text, "signal.Notify") {
			t.Fatal("guardian enters normal setup")
		}
		return
	}
	t.Fatal("main missing")
}
