package main

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type skillSourceRule struct {
	file       string
	hook       string
	imports    []string
	selectors  []string
	hookOnly   []string
	helpers    []string
	types      []string
	hookFields []string
	fields     []string
	stub       string
}

var skillSourceLibraryMethods = map[string][]string{
	"os.File":        {"Close", "Fd", "ReadDir", "Stat"},
	"io/fs.FileInfo": {"IsDir", "Mode", "ModTime", "Size", "Name"},
	"io/fs.FileMode": {"IsRegular"},
	"io/fs.DirEntry": {"Name"},
	"time.Time":      {"Equal", "UTC"},
}

var skillSourceBuiltins = map[string]bool{"append": true, "delete": true, "int": true, "int64": true, "len": true, "make": true, "min": true, "string": true, "uint64": true, "uintptr": true}

var skillSourcePure = map[string]bool{"filepath.IsAbs": true, "filepath.Clean": true, "filepath.Separator": true, "filepath.Rel": true, "filepath.ToSlash": true,
	"strings.Split": true, "strings.ContainsRune": true, "strings.CutPrefix": true, "cortexskills.MaxPathBytes": true}

var skillSourceRules = []skillSourceRule{
	{
		file: "cortex_skills_read_unix.go", hook: "nativeSkillSys",
		imports: []string{"errors", "fmt", "io", "os", "path/filepath", "sort", "strings", "time", "github.com/looptender/looptender/internal/cortexskills", "golang.org/x/sys/unix"},
		selectors: []string{"cortexskills.MaxDepth", "cortexskills.MaxEntries", "cortexskills.MaxFileBytes", "cortexskills.MaxFiles", "cortexskills.MaxPathBytes", "cortexskills.MaxTotalBytes",
			"cortexskills.NotInstalled", "cortexskills.Observation", "cortexskills.Root", "errors.Is", "filepath.Base", "filepath.Clean", "filepath.Dir", "filepath.IsAbs", "filepath.Join",
			"filepath.Rel", "filepath.Separator", "filepath.ToSlash", "fmt.Sprintf", "io.EOF", "io.LimitReader", "io.ReadAll", "os.File", "os.NewFile", "sort.Slice", "strings.HasPrefix",
			"strings.Split", "strings.TrimPrefix", "time.Time", "unix.AT_FDCWD", "unix.AT_SYMLINK_NOFOLLOW", "unix.Close", "unix.EACCES", "unix.ELOOP", "unix.ENOENT", "unix.ENOTDIR",
			"unix.EPERM", "unix.Fstat", "unix.O_CLOEXEC", "unix.O_DIRECTORY", "unix.O_NOFOLLOW", "unix.O_NONBLOCK", "unix.O_RDONLY", "unix.S_IFDIR", "unix.S_IFLNK", "unix.S_IFMT",
			"unix.S_IFREG", "unix.Stat_t"},
		hookOnly:   []string{"unix.Fstatat", "unix.Openat", "unix.Readlinkat"},
		helpers:    []string{"validSkillPath"},
		types:      []string{"skillScanner", "skillSys"},
		hookFields: []string{"stat", "readlink", "open"},
		fields:     []string{"statEntry"},
	},
	{
		file:    "studio_skills_guard_unix.go",
		imports: []string{"errors", "path/filepath", "slices", "strings", "github.com/looptender/looptender/internal/cortexskills", "golang.org/x/sys/unix"},
		selectors: []string{"errors.Is", "errors.New", "filepath.Clean", "filepath.Dir", "slices.Equal", "unix.ENOENT", "filepath.IsAbs", "filepath.Join", "filepath.Rel", "filepath.Separator", "strings.HasPrefix", "strings.Split", "strings.ToLower",
			"cortexskills.MaxPathBytes", "unix.AT_FDCWD", "unix.AT_SYMLINK_NOFOLLOW", "unix.Close", "unix.Fstat", "unix.O_CLOEXEC", "unix.O_DIRECTORY", "unix.O_NOFOLLOW", "unix.O_NONBLOCK",
			"unix.O_RDONLY", "unix.S_IFDIR", "unix.S_IFLNK", "unix.S_IFMT", "unix.S_IFREG", "unix.Stat_t"},
		hookFields: []string{"stat", "readlink", "open"},
		helpers:    []string{"studioHomePath"},
		types:      []string{"studioSkillGuard"},
		stub:       "studio_skills_guard_other.go",
	},
}

func skillSourceParse(t *testing.T) map[string]*ast.File {
	t.Helper()
	pkgs, err := parser.ParseDir(token.NewFileSet(), ".", func(fi fs.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	return pkgs["main"].Files
}

func skillSourceImports(f *ast.File) map[string]string {
	out := map[string]string{}
	for _, im := range f.Imports {
		p, _ := strconv.Unquote(im.Path.Value)
		name := path.Base(p)
		if im.Name != nil {
			name = im.Name.Name
		}
		out[name] = p
	}
	return out
}

func skillSourceVisit(node ast.Node, imports map[string]string, local map[string]bool, hook string, sel func(string, bool), call func(string)) {
	ast.Inspect(node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.ValueSpec:
			if hook != "" && len(x.Names) == 1 && x.Names[0].Name == hook {
				for _, v := range x.Values {
					ast.Inspect(v, func(m ast.Node) bool {
						if s, ok := m.(*ast.SelectorExpr); ok {
							if id, ok := s.X.(*ast.Ident); ok && imports[id.Name] != "" {
								sel(id.Name+"."+s.Sel.Name, true)
							}
						}
						return true
					})
				}
				return false
			}
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && imports[id.Name] != "" && id.Obj == nil {
				sel(id.Name+"."+x.Sel.Name, false)
			}
		case *ast.CallExpr:
			switch fun := ast.Unparen(x.Fun).(type) {
			case *ast.Ident:
				if !local[fun.Name] {
					call(fun.Name)
				}
			case *ast.SelectorExpr, *ast.FuncLit, *ast.ArrayType, *ast.MapType, *ast.ChanType, *ast.FuncType, *ast.InterfaceType:
			default:
				call(types.ExprString(fun))
			}
		}
		return true
	})
}

type skillSourcePackage struct {
	fset  *token.FileSet
	files []*ast.File
	types *types.Package
	info  *types.Info
}

func skillSourceTyped(t *testing.T) *skillSourcePackage {
	t.Helper()
	bp, err := build.ImportDir(".", 0)
	if err != nil {
		t.Fatal(err)
	}
	pkg := &skillSourcePackage{fset: token.NewFileSet(), info: &types.Info{Selections: map[*ast.SelectorExpr]*types.Selection{}, Uses: map[*ast.Ident]types.Object{}}}
	for _, name := range bp.GoFiles {
		f, err := parser.ParseFile(pkg.fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		pkg.files = append(pkg.files, f)
	}
	listed, err := exec.Command("go", "list", "-export", "-deps", "-f", "{{.ImportPath}}\t{{.Export}}", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	exports := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(listed)), "\n") {
		if p, file, ok := strings.Cut(line, "\t"); ok {
			exports[p] = file
		}
	}
	lookup := func(p string) (io.ReadCloser, error) {
		if exports[p] == "" {
			return nil, fmt.Errorf("no export data for %s", p)
		}
		return os.Open(exports[p])
	}
	conf := types.Config{Importer: importer.ForCompiler(pkg.fset, "gc", lookup)}
	if pkg.types, err = conf.Check(bp.ImportPath, pkg.fset, pkg.files, pkg.info); err != nil {
		t.Fatalf("type-checking the package: %v", err)
	}
	return pkg
}

func (pkg *skillSourcePackage) typedFiles() []*ast.File {
	if pkg == nil {
		return nil
	}
	return pkg.files
}

func skillSourceNamed(typ types.Type) *types.Named {
	if p, ok := types.Unalias(typ).(*types.Pointer); ok {
		typ = p.Elem()
	}
	n, _ := types.Unalias(typ).(*types.Named)
	return n
}

func skillSourceOwn(pkg *skillSourcePackage, n *types.Named, names []string) bool {
	return n != nil && n.Obj().Pkg() == pkg.types && slices.Contains(names, n.Obj().Name())
}

func skillSourceSelectorCalls(pkg *skillSourcePackage, file *ast.File, rule skillSourceRule) []string {
	problems := []string{}
	if pkg == nil {
		return problems
	}
	ast.Inspect(file, func(n ast.Node) bool {
		c, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := ast.Unparen(c.Fun).(*ast.SelectorExpr)
		if !ok {
			return true
		}
		selection := pkg.info.Selections[sel]
		if selection == nil {
			return true
		}
		recv := skillSourceNamed(selection.Recv())
		name := sel.Sel.Name
		switch selection.Kind() {
		case types.MethodVal:
			declared := path.Base(pkg.fset.Position(selection.Obj().Pos()).Filename)
			if skillSourceOwn(pkg, recv, rule.types) && declared == rule.file {
				return true
			}
			if recv != nil && recv.Obj().Pkg() != nil && slices.Contains(skillSourceLibraryMethods[recv.Obj().Pkg().Path()+"."+recv.Obj().Name()], name) {
				return true
			}
		case types.FieldVal:
			if skillSourceOwn(pkg, recv, rule.types) && slices.Contains(rule.fields, name) {
				return true
			}
			if skillSourceOwn(pkg, recv, []string{"skillSys"}) && slices.Contains(rule.hookFields, name) {
				if inner, ok := sel.X.(*ast.SelectorExpr); ok && inner.Sel.Name == "sys" {
					if outer := pkg.info.Selections[inner]; outer != nil && outer.Kind() == types.FieldVal && skillSourceOwn(pkg, skillSourceNamed(outer.Recv()), rule.types) {
						return true
					}
				}
			}
		}
		problems = append(problems, fmt.Sprintf("calls %s.%s on %v, which is not a method of %v declared in this file, a hook on their sys field or a listed library method", types.ExprString(sel.X), name, selection.Recv(), rule.types))
		return true
	})
	return problems
}

func TestSkillScannerReachesTheFilesystemOnlyThroughItsHooks(t *testing.T) {
	files := skillSourceParse(t)
	var pkg *skillSourcePackage
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		pkg = skillSourceTyped(t)
	}
	decl := map[string]*ast.FuncDecl{}
	for _, f := range files {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil {
				decl[fd.Name.Name] = fd
			}
		}
	}
	for _, rule := range skillSourceRules {
		var f *ast.File
		for name, file := range files {
			if path.Base(name) == rule.file {
				f = file
			}
		}
		if f == nil {
			t.Fatalf("%s not found", rule.file)
		}
		imports := skillSourceImports(f)
		allowedImports := map[string]bool{}
		for _, p := range rule.imports {
			allowedImports[p] = true
		}
		for _, p := range imports {
			if !allowedImports[p] {
				t.Errorf("%s imports %s", rule.file, p)
			}
		}
		allowed, hookOnly, helpers := map[string]bool{}, map[string]bool{}, map[string]bool{}
		for _, s := range rule.selectors {
			allowed[s] = true
		}
		for _, s := range rule.hookOnly {
			hookOnly[s] = true
		}
		for _, h := range rule.helpers {
			helpers[h] = true
		}
		local := map[string]bool{}
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil {
				local[fd.Name.Name] = true
			}
		}
		skillSourceVisit(f, imports, local, rule.hook, func(s string, inHook bool) {
			switch {
			case inHook && hookOnly[s]:
			case inHook:
				t.Errorf("%s: %s in %s is not a filesystem hook", rule.file, s, rule.hook)
			case !allowed[s]:
				t.Errorf("%s uses %s outside %s", rule.file, s, rule.hook)
			}
		}, func(name string) {
			if !skillSourceBuiltins[name] && !helpers[name] {
				t.Errorf("%s calls %s, defined in another file", rule.file, name)
			}
		})
		var typed *ast.File
		for _, file := range pkg.typedFiles() {
			if path.Base(pkg.fset.Position(file.Pos()).Filename) == rule.file {
				typed = file
			}
		}
		if typed == nil && pkg != nil {
			t.Fatalf("%s was not type-checked", rule.file)
		}
		for _, problem := range skillSourceSelectorCalls(pkg, typed, rule) {
			t.Errorf("%s %s", rule.file, problem)
		}
		for name, file := range files {
			if rule.stub != "" && path.Base(name) == rule.stub && len(file.Imports) != 0 {
				t.Errorf("%s imports packages", rule.stub)
			}
		}
		for _, typ := range rule.types {
			for name, file := range files {
				for _, d := range file.Decls {
					fd, ok := d.(*ast.FuncDecl)
					if !ok || fd.Recv == nil || len(fd.Recv.List) != 1 {
						continue
					}
					rt := fd.Recv.List[0].Type
					if star, ok := rt.(*ast.StarExpr); ok {
						rt = star.X
					}
					if id, ok := rt.(*ast.Ident); ok && id.Name == typ && path.Base(name) != rule.file && path.Base(name) != rule.stub {
						t.Errorf("method %s.%s is declared in %s, outside %s", typ, fd.Name.Name, path.Base(name), rule.file)
					}
				}
			}
		}
		for h := range helpers {
			fd := decl[h]
			if fd == nil {
				t.Errorf("helper %s not found", h)
				continue
			}
			var hf *ast.File
			for _, file := range files {
				for _, d := range file.Decls {
					if d == fd {
						hf = file
					}
				}
			}
			skillSourceVisit(fd, skillSourceImports(hf), map[string]bool{}, "", func(s string, _ bool) {
				if !skillSourcePure[s] {
					t.Errorf("helper %s uses %s", h, s)
				}
			}, func(name string) {
				if !skillSourceBuiltins[name] {
					t.Errorf("helper %s calls %s", h, name)
				}
			})
		}
	}
}

func TestSkillSourceRulesRejectCallsThroughOtherCalleeForms(t *testing.T) {
	const decls = `package main

type peeker struct{}

func (peeker) Peek(string) {}

type reviewFn func(string)

func reviewLstat(string) {}

`
	rule := skillSourceRule{file: "rule.go", types: []string{"skillScanner"}}
	for name, c := range map[string]struct {
		body  string
		wants bool
	}{
		"B1 parenthesised method": {"var rp peeker\n\t(rp.Peek)(p)", true},
		"B2 indexed function":     {"[]reviewFn{reviewLstat}[0](p)", true},
		"B3 parenthesised name":   {"(reviewLstat)(p)", true},
		"builtin in parentheses":  {"_ = (len)(p)", false},
		"conversion":              {"_ = []byte(p)", false},
	} {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "rule.go", decls+"func scan(p string) {\n\t"+c.body+"\n}\n", 0)
		if err != nil {
			t.Fatal(err)
		}
		pkg := &skillSourcePackage{fset: fset, files: []*ast.File{f}, info: &types.Info{Selections: map[*ast.SelectorExpr]*types.Selection{}, Uses: map[*ast.Ident]types.Object{}}}
		if pkg.types, err = (&types.Config{}).Check("main", fset, pkg.files, pkg.info); err != nil {
			t.Fatal(err)
		}
		local := map[string]bool{"scan": true}
		problems := skillSourceSelectorCalls(pkg, f, rule)
		skillSourceVisit(f, map[string]string{}, local, "", func(string, bool) {}, func(callee string) {
			if !skillSourceBuiltins[callee] {
				problems = append(problems, "calls "+callee)
			}
		})
		if got := len(problems) != 0; got != c.wants {
			t.Errorf("%s: problems %v, want any: %v", name, problems, c.wants)
		}
	}
}
