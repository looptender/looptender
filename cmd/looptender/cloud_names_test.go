package main

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/cloud"
	"github.com/looptender/looptender/internal/displayname"
	"github.com/looptender/looptender/internal/state"
)

func TestEveryCoordinatorLikeNameGoesToTheOnlineServiceAsItsLoopID(t *testing.T) {
	for _, name := range []string{
		"Examplecoral · Coordinator (Claude Code)",
		"Examplecoral · Coordinator",
		"Examplecoral · Coordinator 2",
		"Examplecoral · Coordinator (Example (Local))",
		"Examplecoral · Coordinator [beta] (Codex)",
		"Examplecoral · Coordinator (Codex) · nightly",
		"Examplecoral · Coordinator (Codex | Local)",
		"Examplecoral · Coordinator (クロード)",
		"Пример · Coordinator (Codex)",
		"examplecoral · coordinator (codex)",
		"Examplecoral\u00a0·\u00a0Coordinator (Codex)",
		"Examplecoral  ·   Coordinators (Codex)",
		"· Coordinator",
	} {
		if got := cloudLoopName(name, "example-app-coordinator"); got != "example-app-coordinator" {
			t.Errorf("%q went as %q", name, got)
		}
	}
	for _, name := range []string{"Example Notes · Link checker", "Coordinator notes", "example-notes-task"} {
		if got := cloudLoopName(name, "example-notes-task"); got != name {
			t.Errorf("%q went as %q", name, got)
		}
	}
}

func TestTheOnlineServiceGetsEveryCoordinatorAsItsLoopID(t *testing.T) {
	role := &state.LoopRole{Version: 1, Role: state.RoleCoordinator, Project: "Examplecoral", Number: 1}
	moved := displayname.WithRole("Examplecoral · Coordinator (Claude Code)", state.DisplayNameSet, role, "Example (Local)")
	if moved != "Examplecoral · Coordinator (Example (Local))" {
		t.Fatalf("the provider change was not shown: %q", moved)
	}
	names := []string{moved, "Examplecoral · Coordinator 2 [beta] (Codex)", "Examplecoral · Coordinator (クロード)", "Examplecoral · Coordinator"}
	report := dockReport{Loops: []dockLoop{{Key: "task", Name: "example-notes-task", State: "supervising", Naming: &loopNaming{DisplayName: "Example Notes · Link checker", NameSource: "set"}}}}
	for i, n := range names {
		report.Loops = append(report.Loops, dockLoop{Key: fmt.Sprintf("k%d", i), Name: fmt.Sprintf("example-app-coordinator-%d", i+2), State: "supervising", Naming: &loopNaming{DisplayName: n, NameSource: "set"}})
	}
	r := newCloudRig(t)
	cloudSnapshotOf = func(context.Context) ([]byte, error) { return cloudSnapshotJSON(report) }
	r.connected(t, true, cloud.MaskNames)
	check := func(where, s string) {
		t.Helper()
		if strings.Contains(strings.ToLower(s), "examplecoral") {
			t.Fatalf("a coordinator's display name reached %s:\n%s", where, s)
		}
		for i := range names {
			if !strings.Contains(s, fmt.Sprintf("example-app-coordinator-%d", i+2)) {
				t.Fatalf("%s does not name coordinator %d by its ID:\n%s", where, i, s)
			}
		}
		if !strings.Contains(s, "Example Notes · Link checker") {
			t.Fatalf("%s lost the task's name:\n%s", where, s)
		}
	}
	code, out, errs := r.run(t, "preview")
	if code != exitOK {
		t.Fatalf("preview: %d %s", code, errs)
	}
	check("the payload preview", out)
	if code, out, errs := r.run(t, "push"); code != exitOK || !strings.Contains(out, "accepted") {
		t.Fatalf("push: %d %s %s", code, out, errs)
	}
	r.mu.Lock()
	bodies := append([]string{}, r.bodies...)
	r.mu.Unlock()
	if len(bodies) != 1 {
		t.Fatalf("%d requests", len(bodies))
	}
	check("the sent payload", bodies[0])
}

func TestOnlyCloudLoopNameNamesALoopForTheOnlineService(t *testing.T) {
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	snapshotFeeds := map[string]bool{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.AssignStmt:
				for i, lhs := range x.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name == "cloudSnapshotOf" && i < len(x.Rhs) {
						if rhs, ok := x.Rhs[i].(*ast.Ident); !ok || rhs.Name != "readCloudSnapshot" {
							t.Errorf("%s: cloudSnapshotOf is set to something other than readCloudSnapshot", fset.Position(x.Pos()))
						}
					}
				}
			case *ast.ValueSpec:
				for i, id := range x.Names {
					if id.Name == "cloudSnapshotOf" && i < len(x.Values) {
						if rhs, ok := x.Values[i].(*ast.Ident); !ok || rhs.Name != "readCloudSnapshot" {
							t.Errorf("%s: cloudSnapshotOf starts as something other than readCloudSnapshot", fset.Position(x.Pos()))
						}
					}
				}
			case *ast.SelectorExpr:
				if pkg, ok := x.X.(*ast.Ident); ok && pkg.Name == "cloud" && (x.Sel.Name == "ParseSnapshot" || x.Sel.Name == "Build") {
					snapshotFeeds[file] = true
				}
			}
			return true
		})
	}
	for file := range snapshotFeeds {
		if file != "cloud_cmd.go" {
			t.Errorf("%s builds an online service payload outside cloud_cmd.go", file)
		}
	}
	src, err := os.ReadFile("cloud_cmd.go")
	if err != nil {
		t.Fatal(err)
	}
	f, err := parser.ParseFile(fset, "cloud_cmd.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		body := string(src[fset.Position(fn.Body.Pos()).Offset:fset.Position(fn.Body.End()).Offset])
		switch fn.Name.Name {
		case "readCloudSnapshot":
			if !strings.Contains(body, "cloudSnapshotJSON(") || strings.Contains(body, "buildStudioSnapshot(") {
				t.Error("readCloudSnapshot does not go through cloudSnapshotJSON")
			}
		case "cloudSnapshotJSON":
			if !strings.Contains(body, "cloudLoopName(") {
				t.Error("cloudSnapshotJSON does not name loops with cloudLoopName")
			}
		default:
			if strings.Contains(body, "buildStudioSnapshot(") {
				t.Errorf("%s reads the Studio snapshot for the online service without cloudSnapshotJSON", fn.Name.Name)
			}
		}
	}
	var text []string
	var walk func(prefix string, typ reflect.Type)
	walk = func(prefix string, typ reflect.Type) {
		switch typ.Kind() {
		case reflect.Pointer, reflect.Slice:
			walk(prefix+"[]", typ.Elem())
		case reflect.Struct:
			if typ.PkgPath() == "time" {
				return
			}
			for i := 0; i < typ.NumField(); i++ {
				walk(prefix+"."+typ.Field(i).Name, typ.Field(i).Type)
			}
		case reflect.String:
			text = append(text, prefix)
		case reflect.Map:
			text = append(text, prefix+"{}")
		}
	}
	walk("Snapshot", reflect.TypeOf(cloud.Snapshot{}))
	slices.Sort(text)
	want := []string{"Snapshot.Build", "Snapshot.Loops[].Key", "Snapshot.Loops[].Lanes.Items[].State", "Snapshot.Loops[].Lanes.Items[].Title", "Snapshot.Loops[].Model", "Snapshot.Loops[].Name", "Snapshot.Loops[].Provider", "Snapshot.Loops[].State", "Snapshot.Loops[].Supervisor", "Snapshot.NeedsYou[].By", "Snapshot.NeedsYou[].Key", "Snapshot.NeedsYou[].Kind", "Snapshot.NeedsYou[].Waiting"}
	if !slices.Equal(text, want) {
		t.Fatalf("the online service reads text fields %v; a new one needs a review of whether it can carry a display name, then this list", text)
	}
}
