package control

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The static check of the code that handles a decisions record. It parses
// source, so it proves only what it looks at:
//
//   - Every reference to a member of an imported package (a call or a
//     function value, under any import alias) must be on decisionsAllowedRefs,
//     or on decisionsScopedRefs for the function it is in ("" is package
//     level). An open, a read, a copy, readlink, exec or a helper in another
//     package that is not listed fails it.
//   - Every call of a same-package function by name must be on
//     decisionsSamePackage for that file, so a new local helper is reviewed.
//   - In prompt.go only ComposeGoal is checked: the one function there that
//     handles the record.
//   - LoadDecisionsRecord may be called only from decisionsRecordFiles.
//
// It does not look at method calls on values (an *os.File can come only from
// an open, which is covered), reflection, cgo, or what the agent does with
// the path it is given.
type decisionsSource struct {
	path string
	only string // check only this function; "" checks the whole file
}

func decisionsRecordFiles() []decisionsSource {
	cmd := filepath.Join("..", "..", "cmd", "looptender")
	return []decisionsSource{
		{path: "decisions_record.go"},
		{path: filepath.Join(cmd, "decisions_record.go")},
		{path: filepath.Join(cmd, "init_decisions.go")},
		{path: filepath.Join(cmd, "init_decisions_create_unix.go")},
		{path: filepath.Join(cmd, "init_decisions_create_windows.go")},
		{path: filepath.Join("..", "prompt", "prompt.go"), only: "ComposeGoal"},
		{path: filepath.Join("..", "prompt", "prompt.go"), only: "ObserveSharedPointers"},
		{path: filepath.Join("..", "prompt", "prompt.go"), only: "PointerLines"},
	}
}

var decisionsAllowedRefs = map[string]bool{}

func init() {
	for _, r := range []string{
		"encoding/json.Marshal", "encoding/json.MarshalIndent", "encoding/json.Unmarshal", "encoding/json.NewEncoder",
		"errors.New", "errors.Is", "fmt.Errorf", "fmt.Fprintf", "fmt.Fprintln", "fmt.Sprintf",
		"flag.NewFlagSet", "flag.ContinueOnError", "flag.ErrHelp", "io.Discard",
		"io/fs.ErrNotExist", "io/fs.ModeSymlink",
		"os.Lstat", "os.MkdirAll", "os.Remove", "os.ErrNotExist", "os.Getenv",
		"path/filepath.Join", "path/filepath.Dir", "path/filepath.Base", "path/filepath.Clean", "path/filepath.IsAbs", "path/filepath.Rel", "path/filepath.Separator",
		"strconv.QuoteToGraphic", "strings.HasPrefix", "strings.TrimPrefix", "io.Writer",
		"time.Time", "time.Now", "unicode.IsGraphic", "unicode/utf8.ValidString",
		"github.com/looptender/looptender/internal/config.Config", "github.com/looptender/looptender/internal/config.Load", "github.com/looptender/looptender/internal/config.Loop", "github.com/looptender/looptender/internal/config.DefaultPath",
		"github.com/looptender/looptender/internal/lock.AcquireNamed", "github.com/looptender/looptender/internal/lock.Control", "github.com/looptender/looptender/internal/lock.ErrHeld",
		"github.com/looptender/looptender/internal/registry.Load", "github.com/looptender/looptender/internal/prompt.DecisionsRecordObserver",
		"github.com/looptender/looptender/internal/userdir.Config", "github.com/looptender/looptender/internal/userdir.State",
	} {
		decisionsAllowedRefs[r] = true
	}
}

// decisionsScopedRefs are allowed only in one function: reading the
// reference decisions-record.json (never the record), and the one place
// filepath.EvalSymlinks is named, the package-level decisionsResolve.
var decisionsScopedRefs = map[string]map[string]bool{
	"LoadDecisionsRecord": {"github.com/looptender/looptender/internal/snapshot.OpenRecord": true, "io.ReadAll": true, "io.LimitReader": true},
	"":                    {"path/filepath.EvalSymlinks": true},
	// Setup creates the record empty: write-only, exclusive, closed at once.
	"createDecisionsRecordEmpty": {
		"os.OpenFile": true, "os.SameFile": true, "os.O_WRONLY": true, "os.O_CREATE": true, "os.O_EXCL": true,
		"golang.org/x/sys/unix.Open": true, "golang.org/x/sys/unix.Openat": true, "golang.org/x/sys/unix.Close": true,
		"golang.org/x/sys/unix.O_RDONLY": true, "golang.org/x/sys/unix.O_WRONLY": true, "golang.org/x/sys/unix.O_DIRECTORY": true, "golang.org/x/sys/unix.O_NOFOLLOW": true,
		"golang.org/x/sys/unix.O_CLOEXEC": true, "golang.org/x/sys/unix.O_CREAT": true, "golang.org/x/sys/unix.O_EXCL": true, "strings.Split": true,
	},
}

// decisionsSamePackage are the same-package functions each file may call.
var decisionsSamePackage = map[string][]string{
	"decisions_record.go": {"writeAtomic", "decisionsLstat", "decisionsResolve"},
	"cmd":                 {"bbThreadOf", "configDefault", "configFlagHelp", "registryDirectory", "supervisedBy", "when", "checkDecisionsRecordPath", "decisionsForbiddenRoots", "createDecisionsRecordEmpty"},
	"prompt.go":           {"ComposeGoal", "ObserveSharedPointers", "PointerLines", "DecisionsRecordObserver", "MemoryDirObserver", "decisionsRecordUnusable", "memoryDirUnusable", "memoryWorkUnusable"},
}

// decisionsControlOthers are the members of package control, defined
// outside decisions_record.go, that the checked files may use. Members
// defined in decisions_record.go are checked there and allowed by name from
// its own declarations; any other control function must be listed here on
// purpose.
var decisionsControlOthers = map[string]bool{
	"CheckOwner": true, "Load": true, "LoadGoal": true, "GoalSpec": true, "SupervisedLoopVar": true,
	"LoadMemoryDir": true, "MemoryDirPresent": true, "MemoryDirMissing": true, "MemoryDirUnavailable": true,
}

// decisionsControlOwn are the top-level names decisions_record.go declares.
func decisionsControlOwn(t *testing.T) map[string]bool {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "decisions_record.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	own := map[string]bool{}
	for _, d := range f.Decls {
		switch x := d.(type) {
		case *ast.FuncDecl:
			if x.Recv == nil {
				own[x.Name.Name] = true
			}
		case *ast.GenDecl:
			for _, sp := range x.Specs {
				switch v := sp.(type) {
				case *ast.TypeSpec:
					own[v.Name.Name] = true
				case *ast.ValueSpec:
					for _, n := range v.Names {
						own[n.Name] = true
					}
				}
			}
		}
	}
	return own
}

func TestDecisionsRecordNeverOpensStatic(t *testing.T) {
	own := decisionsControlOwn(t)
	builtin := map[string]bool{"len": true, "append": true, "make": true, "new": true, "string": true, "int64": true, "panic": true}
	for _, src := range decisionsRecordFiles() {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, src.path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		imports := map[string]string{}
		for _, im := range f.Imports {
			p, _ := strconv.Unquote(im.Path.Value)
			name := filepath.Base(p)
			if im.Name != nil {
				name = im.Name.Name
			}
			imports[name] = p
		}
		declared := map[string]bool{}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil {
				declared[fn.Name.Name] = true
			}
		}
		key := filepath.Base(src.path)
		if strings.Contains(src.path, filepath.Join("cmd", "looptender")) {
			key = "cmd"
		}
		samePackage := map[string]bool{}
		for _, n := range decisionsSamePackage[key] {
			samePackage[n] = true
		}
		check := func(scope string, node ast.Node) {
			locals := map[string]bool{}
			ast.Inspect(node, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.AssignStmt:
					for _, l := range x.Lhs {
						if id, ok := l.(*ast.Ident); ok {
							locals[id.Name] = true
						}
					}
				case *ast.SelectorExpr:
					id, ok := x.X.(*ast.Ident)
					if !ok {
						return true
					}
					p, isImport := imports[id.Name]
					if !isImport {
						return true
					}
					ref := p + "." + x.Sel.Name
					if strings.HasSuffix(p, "/internal/control") {
						if !own[x.Sel.Name] && !decisionsControlOthers[x.Sel.Name] {
							t.Errorf("%s: %s refers to control.%s, which is neither in decisions_record.go nor listed", src.path, scopeName(scope), x.Sel.Name)
						}
						return true
					}
					if !decisionsAllowedRefs[ref] && !decisionsScopedRefs[scope][ref] {
						t.Errorf("%s: %s refers to %s", src.path, scopeName(scope), ref)
					}
				case *ast.CallExpr:
					if id, ok := x.Fun.(*ast.Ident); ok && !builtin[id.Name] && !locals[id.Name] && !(declared[id.Name] && src.only == "") && !samePackage[id.Name] && !isLocalType(id.Name) {
						t.Errorf("%s: %s calls same-package %s, which is not listed", src.path, scopeName(scope), id.Name)
					}
				}
				return true
			})
		}
		for _, d := range f.Decls {
			switch x := d.(type) {
			case *ast.FuncDecl:
				if src.only == "" || x.Name.Name == src.only {
					check(x.Name.Name, x)
				}
			case *ast.GenDecl:
				if src.only == "" && x.Tok != token.IMPORT {
					check("", x)
				}
			}
		}
	}
}

func scopeName(s string) string {
	if s == "" {
		return "package level"
	}
	return s
}

// isLocalType is a conversion to a type declared in these files.
func isLocalType(name string) bool {
	switch name {
	case "DecisionsRecord", "DecisionsRecordStamp", "DecisionsRecordObservation":
		return true
	}
	return false
}

// LoadDecisionsRecord, which yields the path, is called only from the files
// the static check covers.
func TestDecisionsRecordLoadedOnlyInCheckedFiles(t *testing.T) {
	root := filepath.Join("..", "..")
	allowed := map[string]bool{}
	for _, src := range decisionsRecordFiles() {
		p, _ := filepath.Abs(src.path)
		allowed[p] = true
	}
	var found []string
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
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
		if err != nil || !strings.Contains(string(b), "LoadDecisionsRecord(") {
			return nil
		}
		if abs, _ := filepath.Abs(path); !allowed[abs] {
			found = append(found, path)
		}
		return nil
	})
	sort.Strings(found)
	if len(found) != 0 {
		t.Fatalf("LoadDecisionsRecord called outside the checked files: %v", found)
	}
}
