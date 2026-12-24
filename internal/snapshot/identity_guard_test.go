package snapshot

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	twoNamesNow       = "asks whether two names are one file now, not whether a file was replaced"
	againstHandle     = "compares an open or created file with what its name holds at that moment"
	fixedAtOnce       = "the first comparison follows the read at once and fixes the identity"
	socketIsReparse   = "Go reads a socket's identity from a handle, because it is a reparse point"
	refusedOnWindows  = "Windows is refused before the comparison"
	identityGuardHelp = "%s passes a result of os.Lstat or os.Stat to os.SameFile. On Windows Go reads that identity only at the comparison, so a replaced file is compared with itself. Use snapshot.Lstat or snapshot.Stat, or add the function to lateIdentityAllowed with the reason it is safe."
)

var lateIdentityAllowed = map[string]string{
	"cmd/looptender/accounts_default_login.go runnableBBProgram":                 twoNamesNow,
	"cmd/looptender/accounts_usage_scheduler.go accountUsageSchedulerMode":       fixedAtOnce,
	"cmd/looptender/adopt_build.go launchExecutable":                             twoNamesNow,
	"cmd/looptender/adopt_build.go verify":                                       againstHandle,
	"cmd/looptender/client_completion_delegation.go completionOrigin":            refusedOnWindows,
	"cmd/looptender/client_completion_renewal.go renewalRead":                    refusedOnWindows,
	"cmd/looptender/control_freeze.go unchanged":                                 refusedOnWindows,
	"cmd/looptender/cortex_coordinator_files_windows.go createCortexFileChecked": againstHandle,
	"cmd/looptender/fallbacks_add.go commitFallbackAddLocked":                    againstHandle,
	"cmd/looptender/goal_duplicates.go inspectDuplicateGoals":                    refusedOnWindows,
	"cmd/looptender/goal_duplicates.go sameDuplicateGoalCapture":                 refusedOnWindows,
	"cmd/looptender/init_decisions_create_windows.go createDecisionsRecordEmpty": againstHandle,
	"cmd/looptender/init_memory_create.go Created":                               refusedOnWindows,
	"cmd/looptender/init_memory_create.go Published":                             refusedOnWindows,
	"cmd/looptender/init_memory_create.go mkdirPlanned":                          refusedOnWindows,
	"cmd/looptender/init_memory_create.go verify":                                refusedOnWindows,
	"cmd/looptender/init_memory_create.go verifyBytes":                           refusedOnWindows,
	"cmd/looptender/memory.go memoryReadLimited":                                 refusedOnWindows,
	"cmd/looptender/memory_package.go identities":                                refusedOnWindows,
	"cmd/looptender/memory_package.go validate":                                  refusedOnWindows,
	"cmd/looptender/memory_references_directory.go finishDirectory":              refusedOnWindows,
	"cmd/looptender/memory_references_directory.go openDirectory":                refusedOnWindows,
	"cmd/looptender/memory_references_directory.go referenceAncestorsSame":       refusedOnWindows,
	"cmd/looptender/memory_references_service.go readMemoryReferenceServiceWith": refusedOnWindows,
	"cmd/looptender/memory_upgrade.go historicalTarget":                          twoNamesNow,
	"cmd/looptender/panel_server.go runPanelServer":                              refusedOnWindows,
	"cmd/looptender/prompt_prefix.go checkProgramWith":                           twoNamesNow,
	"cmd/looptender/remote_cmd.go serveRemoteSocket":                             socketIsReparse,
	"cmd/looptender/replace_build.go buildSameFile":                              refusedOnWindows,
	"cmd/looptender/replace_build.go fileRefusal":                                refusedOnWindows,
	"cmd/looptender/service.go readServiceFileMode":                              refusedOnWindows,
	"cmd/looptender/service_binary.go serviceBinaryDigest":                       refusedOnWindows,
	"cmd/looptender/service_budget.go publishBudgetFile":                         refusedOnWindows,
	"cmd/looptender/usage_evidence.go loadUsageEvidenceWithOpen":                 refusedOnWindows,
	"cmd/looptender/usage_rank.go readUsageRankFile":                             refusedOnWindows,
	"internal/config/filename.go DefaultPath":                                    twoNamesNow,
	"internal/control/decisions_record.go decisionsSameUnder":                    twoNamesNow,
	"internal/lock/evidence.go openEvidenceWith":                                 refusedOnWindows,
	"internal/lock/inspect.go Inspect":                                           againstHandle,
	"internal/registry/registry.go sameFile":                                     twoNamesNow,
	"internal/report/sessionpipe_pending_publish.go ownedPendingStage":           refusedOnWindows,
	"internal/session/session.go Sibling":                                        twoNamesNow,
	"internal/snapshot/open_windows.go Stat":                                     fixedAtOnce,
	"internal/userdir/move.go Rewrite":                                           twoNamesNow,
	"internal/userdir/move.go placesAt":                                          twoNamesNow,
	"internal/userdir/userdir.go sameDirectory":                                  twoNamesNow,
}

type emptyImports struct{}

func (emptyImports) Import(path string) (*types.Package, error) {
	p := types.NewPackage(path, filepath.Base(path))
	p.MarkComplete()
	return p, nil
}

type identityPackage struct {
	files   map[string]*ast.File
	info    types.Info
	held    map[types.Object]bool
	readers map[types.Object]map[int]bool
	sinks   map[types.Object]map[int]bool
	grew    bool
}

func newIdentityPackage(set *token.FileSet, files map[string]*ast.File) *identityPackage {
	p := &identityPackage{
		files:   files,
		info:    types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}},
		held:    map[types.Object]bool{},
		readers: map[types.Object]map[int]bool{},
		sinks:   map[types.Object]map[int]bool{},
	}
	config := types.Config{Importer: emptyImports{}, Error: func(error) {}}
	_, _ = config.Check("example", set, slices.Collect(maps.Values(files)), &p.info)
	for p.grew = true; p.grew; {
		p.grew = false
		for _, file := range files {
			for _, d := range file.Decls {
				p.spread(d)
			}
		}
	}
	return p
}

func (p *identityPackage) object(e ast.Expr) types.Object {
	switch e := e.(type) {
	case *ast.Ident:
		return p.info.ObjectOf(e)
	case *ast.SelectorExpr:
		if s := p.info.Selections[e]; s != nil {
			return s.Obj()
		}
		return p.info.ObjectOf(e.Sel)
	case *ast.ParenExpr:
		return p.object(e.X)
	}
	return nil
}

func (p *identityPackage) hold(o types.Object) {
	if o != nil && !p.held[o] {
		p.held[o] = true
		p.grew = true
	}
}

func (p *identityPackage) note(set map[types.Object]map[int]bool, o types.Object, index int) {
	if o == nil || set[o][index] {
		return
	}
	if set[o] == nil {
		set[o] = map[int]bool{}
	}
	set[o][index] = true
	p.grew = true
}

func (p *identityPackage) fromOS(e ast.Expr, names ...string) bool {
	s, ok := e.(*ast.SelectorExpr)
	if !ok || !slices.Contains(names, s.Sel.Name) {
		return false
	}
	x, ok := s.X.(*ast.Ident)
	if !ok {
		return false
	}
	pkg, ok := p.info.Uses[x].(*types.PkgName)
	return ok && pkg.Imported().Path() == "os"
}

func (p *identityPackage) lateResults(call *ast.CallExpr) map[int]bool {
	if p.fromOS(call.Fun, "Lstat", "Stat") {
		return map[int]bool{0: true}
	}
	if o := p.object(call.Fun); o != nil {
		return p.readers[o]
	}
	return nil
}

func (p *identityPackage) late(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.Ident, *ast.SelectorExpr:
		return p.held[p.object(e)]
	case *ast.IndexExpr:
		return p.late(e.X)
	case *ast.ParenExpr:
		return p.late(e.X)
	case *ast.CompositeLit:
		_, isStruct := p.structOf(e)
		return !isStruct && slices.ContainsFunc(e.Elts, func(e ast.Expr) bool {
			if kv, ok := e.(*ast.KeyValueExpr); ok {
				e = kv.Value
			}
			return p.late(e)
		})
	case *ast.CallExpr:
		if name, ok := e.Fun.(*ast.Ident); ok && name.Name == "append" {
			return slices.ContainsFunc(e.Args, p.late)
		}
		return p.lateResults(e)[0]
	}
	return false
}

func (p *identityPackage) structOf(lit *ast.CompositeLit) (*types.Struct, bool) {
	t := p.info.TypeOf(lit)
	if t == nil {
		return nil, false
	}
	s, ok := t.Underlying().(*types.Struct)
	return s, ok
}

func (p *identityPackage) store(to types.Object, from ast.Expr) {
	if p.late(from) {
		p.hold(to)
	}
	if p.fromOS(from, "Lstat", "Stat") {
		p.note(p.readers, to, 0)
	}
	if p.fromOS(from, "SameFile") {
		p.note(p.sinks, to, 0)
		p.note(p.sinks, to, 1)
	}
	switch from := from.(type) {
	case *ast.FuncLit:
		ast.Inspect(from.Body, func(n ast.Node) bool {
			if r, ok := n.(*ast.ReturnStmt); ok {
				p.results(to, r)
			}
			_, nested := n.(*ast.FuncLit)
			return !nested
		})
	case *ast.Ident, *ast.SelectorExpr:
		if o := p.object(from); o != nil {
			for i := range p.readers[o] {
				p.note(p.readers, to, i)
			}
			for i := range p.sinks[o] {
				p.note(p.sinks, to, i)
			}
		}
	}
}

func (p *identityPackage) target(e ast.Expr) types.Object {
	if x, ok := e.(*ast.IndexExpr); ok {
		return p.target(x.X)
	}
	return p.object(e)
}

func (p *identityPackage) assign(to, from []ast.Expr) {
	if len(from) == 1 && len(to) > 1 {
		if call, ok := from[0].(*ast.CallExpr); ok {
			for i := range p.lateResults(call) {
				if i < len(to) {
					p.hold(p.target(to[i]))
				}
			}
		}
		return
	}
	for i := range min(len(to), len(from)) {
		p.store(p.target(to[i]), from[i])
	}
}

func (p *identityPackage) results(of types.Object, r *ast.ReturnStmt) {
	if len(r.Results) == 1 {
		if call, ok := r.Results[0].(*ast.CallExpr); ok {
			for i := range p.lateResults(call) {
				p.note(p.readers, of, i)
			}
			return
		}
	}
	for i, e := range r.Results {
		if p.late(e) {
			p.note(p.readers, of, i)
		}
	}
}

func (p *identityPackage) compared(call *ast.CallExpr) []ast.Expr {
	if p.fromOS(call.Fun, "SameFile") {
		return call.Args
	}
	var out []ast.Expr
	if o := p.object(call.Fun); o != nil {
		for i := range p.sinks[o] {
			if i < len(call.Args) {
				out = append(out, call.Args[i])
			}
		}
	}
	return out
}

func (p *identityPackage) spread(d ast.Decl) {
	var self types.Object
	var params *types.Tuple
	if fn, ok := d.(*ast.FuncDecl); ok {
		self = p.info.Defs[fn.Name]
		if sig, ok := self.Type().(*types.Signature); ok {
			params = sig.Params()
		}
	}
	var stack []ast.Node
	ast.Inspect(d, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		switch n := n.(type) {
		case *ast.AssignStmt:
			p.assign(n.Lhs, n.Rhs)
		case *ast.ValueSpec:
			names := make([]ast.Expr, len(n.Names))
			for i, name := range n.Names {
				names[i] = name
			}
			p.assign(names, n.Values)
		case *ast.RangeStmt:
			if n.Value != nil && p.late(n.X) {
				p.hold(p.target(n.Value))
			}
		case *ast.CompositeLit:
			p.composite(n)
		case *ast.CallExpr:
			for _, e := range p.compared(n) {
				for i := range params.Len() {
					if p.object(e) == params.At(i) {
						p.note(p.sinks, self, i)
					}
				}
			}
			p.arguments(n)
		case *ast.ReturnStmt:
			if self != nil && !slices.ContainsFunc(stack, func(n ast.Node) bool { _, ok := n.(*ast.FuncLit); return ok }) {
				p.results(self, n)
			}
		}
		return true
	})
}

func (p *identityPackage) arguments(call *ast.CallExpr) {
	o := p.object(call.Fun)
	if o == nil {
		return
	}
	sig, ok := o.Type().(*types.Signature)
	if !ok {
		return
	}
	for i := range min(sig.Params().Len(), len(call.Args)) {
		if _, isFunc := sig.Params().At(i).Type().(*types.Signature); isFunc {
			p.store(sig.Params().At(i), call.Args[i])
		}
	}
}

func (p *identityPackage) composite(lit *ast.CompositeLit) {
	fields, ok := p.structOf(lit)
	if !ok {
		return
	}
	for i, e := range lit.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			if key, ok := kv.Key.(*ast.Ident); ok {
				p.store(p.info.Uses[key], kv.Value)
			}
		} else if i < fields.NumFields() {
			p.store(fields.Field(i), e)
		}
	}
}

func (p *identityPackage) findings() map[string]bool {
	found := map[string]bool{}
	for name, file := range p.files {
		for _, d := range file.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok && slices.ContainsFunc(p.compared(call), p.late) {
					found[name+" "+fn.Name.Name] = true
				}
				return true
			})
		}
	}
	return found
}

func lateIdentities(t *testing.T, root string) map[string]bool {
	t.Helper()
	target := build.Default
	target.GOOS, target.GOARCH, target.CgoEnabled = "windows", "amd64", false
	packages := map[string]map[string]*ast.File{}
	set := token.NewFileSet()
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" || d.Name() == "node_modules" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			dir := filepath.Dir(path)
			if ok, err := target.MatchFile(dir, d.Name()); err != nil || !ok {
				return err
			}
			file, err := parser.ParseFile(set, path, nil, 0)
			if err != nil {
				return err
			}
			if packages[dir] == nil {
				packages[dir] = map[string]*ast.File{}
			}
			rel, err := filepath.Rel(root, path)
			packages[dir][filepath.ToSlash(rel)] = file
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	found := map[string]bool{}
	for _, files := range packages {
		for name := range newIdentityPackage(set, files).findings() {
			found[name] = true
		}
	}
	return found
}

func TestReplacedFileChecksReadIdentityFirst(t *testing.T) {
	found := lateIdentities(t, filepath.Join("..", ".."))
	for name := range found {
		if lateIdentityAllowed[name] == "" {
			t.Errorf(identityGuardHelp, name)
		}
	}
	for name := range lateIdentityAllowed {
		if !found[name] {
			t.Errorf("%s is in lateIdentityAllowed but no longer needs to be; remove it", name)
		}
	}
}

func TestReplacedFileGuardFollowsTheIdentity(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		want bool
	}{
		"variable":               {`func f(p string, o os.FileInfo) bool { a, _ := os.Lstat(p); return os.SameFile(a, o) }`, true},
		"followed link":          {`func f(p string, o os.FileInfo) bool { a, _ := os.Stat(p); return os.SameFile(o, a) }`, true},
		"function":               {`func g(p string) (int, os.FileInfo) { a, _ := os.Lstat(p); return 1, a }; func f(p string, o os.FileInfo) bool { _, a := g(p); return os.SameFile(a, o) }`, true},
		"field":                  {`type s struct { n int; i os.FileInfo }; func g(p string) s { a, _ := os.Lstat(p); return s{1, a} }; func f(x, y s) bool { return os.SameFile(x.i, y.i) }`, true},
		"list":                   {`type s struct { i []os.FileInfo }; func f(x *s, p string, o os.FileInfo) bool { a, _ := os.Lstat(p); x.i = append(x.i, a); return os.SameFile(o, x.i[0]) }`, true},
		"parameter":              {`func same(a, b os.FileInfo) bool { return os.SameFile(a, b) }; func f(p string, o os.FileInfo) bool { a, _ := os.Lstat(p); return same(o, a) }`, true},
		"injected reader":        {`type s struct { look func(string) (os.FileInfo, error) }; var x = s{look: os.Lstat}; func f(p string, o os.FileInfo) bool { a, _ := x.look(p); return os.SameFile(a, o) }`, true},
		"replaced function":      {`var look = os.Lstat; var same = os.SameFile; func f(p string, o os.FileInfo) bool { a, _ := look(p); return same(a, o) }`, true},
		"helper":                 {`func f(p string, o os.FileInfo) bool { a, _ := snapshot.Lstat(p); return os.SameFile(a, o) }`, false},
		"open file":              {`func f(h *os.File, o os.FileInfo) bool { a, _ := h.Stat(); return os.SameFile(a, o) }`, false},
		"other variable":         {`func f(h *os.File, p string, o os.FileInfo) bool { if a, err := os.Lstat(p); err != nil { return a == nil }; a, _ := h.Stat(); return os.SameFile(a, o) }`, false},
		"field of the same name": {`type s struct { i os.FileInfo }; type u struct { i os.FileInfo }; func g(p string) u { a, _ := os.Lstat(p); return u{a} }; func f(x s, o os.FileInfo) bool { return os.SameFile(x.i, o) }`, false},
		"never compared":         {`func f(p string) bool { a, _ := os.Lstat(p); return a.IsDir() }`, false},
	} {
		t.Run(name, func(t *testing.T) {
			set := token.NewFileSet()
			file, err := parser.ParseFile(set, "example.go", "package example\nimport \"os\"\nimport \"example.com/snapshot\"\n"+tc.body, 0)
			if err != nil {
				t.Fatal(err)
			}
			got := newIdentityPackage(set, map[string]*ast.File{"example.go": file}).findings()
			if got["example.go f"] != tc.want {
				t.Fatalf("found %s, want %s", strconv.FormatBool(got["example.go f"]), strconv.FormatBool(tc.want))
			}
		})
	}
}

func TestIdentityIsReadWithTheFile(t *testing.T) {
	for _, reader := range []struct {
		name string
		read func(string) (os.FileInfo, error)
	}{{"Lstat", Lstat}, {"Stat", Stat}} {
		for _, kind := range []string{"file", "folder", "target of a link"} {
			t.Run(reader.name+" "+kind, func(t *testing.T) {
				dir := t.TempDir()
				path := filepath.Join(dir, "example")
				create := func() {
					var err error
					if kind == "folder" {
						err = os.Mkdir(path, 0o700)
					} else {
						err = os.WriteFile(path, []byte("example"), 0o600)
					}
					if err != nil {
						t.Fatal(err)
					}
				}
				create()
				name := path
				if kind == "target of a link" {
					if reader.name == "Lstat" {
						t.Skip("Lstat describes the link itself")
					}
					name = filepath.Join(dir, "link")
					if err := os.Symlink(path, name); err != nil {
						t.Skipf("cannot create a symbolic link here: %v", err)
					}
				}
				before, err := reader.read(name)
				if err != nil {
					t.Fatal(err)
				}
				same, err := reader.read(name)
				if err != nil || !os.SameFile(before, same) {
					t.Fatalf("an unchanged file is not the same: %v", err)
				}
				before, err = reader.read(name)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path, path+"-old"); err != nil {
					t.Fatal(err)
				}
				create()
				now, err := os.Stat(name)
				if err != nil {
					t.Fatal(err)
				}
				if os.SameFile(before, now) {
					t.Fatal("the replacement was taken for the file read before it")
				}
				old, err := os.Stat(path + "-old")
				if err != nil || !os.SameFile(before, old) {
					t.Fatalf("the file read first is not recognised under its new name: %v", err)
				}
			})
		}
	}
}
