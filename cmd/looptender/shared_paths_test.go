package main

import (
	"bytes"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"runtime"
	"strings"
	"testing"
)

type sharedPathsPanicReader struct{}

func (sharedPathsPanicReader) Read([]byte) (int, error) { panic("invalid argv reached input") }

type sharedPathsFailedWriter struct{}

func (sharedPathsFailedWriter) Write([]byte) (int, error) {
	return 0, errors.New("private writer failure")
}
func TestSharedPathsCommandStrictBoundary(t *testing.T) {
	for _, args := range [][]string{nil, {"describe"}, {"describe", "--json", "--request-stdin"}, {"collect", "--request-stdin", "--json", "private-extra"}, {"unknown", "--request-stdin", "--json"}} {
		var out bytes.Buffer
		if code := sharedPathsCommand(args, sharedPathsPanicReader{}, &out); code != 0 || out.String() != `{"version":1,"outcome":"unavailable","code":"invalid_request"}` {
			t.Fatal("invalid argv boundary", code, out.String())
		}
	}
	if code := sharedPathsCommand(nil, sharedPathsPanicReader{}, sharedPathsFailedWriter{}); code == 0 {
		t.Fatal("writer failure accepted")
	}
	var out bytes.Buffer
	if code := sharedPathsCommand([]string{"describe", "--request-stdin", "--json"}, strings.NewReader(`{"secret":"DO_NOT_PRINT"}`), &out); code != 0 || strings.Contains(out.String(), "DO_NOT_PRINT") {
		t.Fatal("private error output")
	}
}
func TestSharedPathsCommandDispatchBeforeRuntime(t *testing.T) {
	f, e := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	if e != nil {
		t.Fatal(e)
	}
	var body *ast.BlockStmt
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == "main" {
			body = fn.Body
		}
	}
	if body == nil || len(body.List) < 3 {
		t.Fatal("main missing")
	}
	for i, name := range []string{"RunGuardian", "sharedPathsCommand"} {
		found := false
		ast.Inspect(body.List[i], func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.Ident:
				if v.Name == name {
					found = true
				}
				if v.Name == "MaybeRunTurn" {
					t.Fatal("ordinary runner before hidden dispatch")
				}
			}
			return true
		})
		if !found {
			t.Fatalf("dispatch %s not at position %d", name, i)
		}
	}
}

func TestSharedPathsCommandRequestOverflow(t *testing.T) {
	var out bytes.Buffer
	code := sharedPathsCommand([]string{"describe", "--request-stdin", "--json"}, strings.NewReader(strings.Repeat(" ", (256<<10)+1)), &out)
	expected := "resource_limit"
	if runtime.GOOS != "darwin" {
		expected = "unsupported_platform"
	}
	if code != 0 || !strings.Contains(out.String(), `"code":"`+expected+`"`) {
		t.Fatal(code, out.String())
	}
}
