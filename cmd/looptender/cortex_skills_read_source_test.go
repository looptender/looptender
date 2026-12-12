package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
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
	"*os.File":    {"Close", "Fd", "ReadDir", "Stat"},
	"fs.FileInfo": {"IsDir", "Mode", "ModTime", "Size", "Name"},
	"fs.FileMode": {"IsRegular"},
	"fs.DirEntry": {"Name"},
	"time.Time":   {"Equal", "UTC"},
}

func skillSourceLibraryTypes() map[string]reflect.Type {
	return map[string]reflect.Type{
		"*os.File":    reflect.TypeOf(&os.File{}),
		"fs.FileInfo": reflect.TypeOf((*fs.FileInfo)(nil)).Elem(),
		"fs.FileMode": reflect.TypeOf(fs.FileMode(0)),
		"fs.DirEntry": reflect.TypeOf((*fs.DirEntry)(nil)).Elem(),
		"time.Time":   reflect.TypeOf(time.Time{}),
	}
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
		imports: []string{"errors", "path/filepath", "strings", "github.com/looptender/looptender/internal/cortexskills", "golang.org/x/sys/unix"},
		selectors: []string{"errors.New", "filepath.Dir", "filepath.IsAbs", "filepath.Join", "filepath.Rel", "filepath.Separator", "strings.HasPrefix", "strings.Split", "strings.ToLower",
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
			if id, ok := x.Fun.(*ast.Ident); ok && !local[id.Name] {
				call(id.Name)
			}
		}
		return true
	})
}

func TestSkillScannerReachesTheFilesystemOnlyThroughItsHooks(t *testing.T) {
	files := skillSourceParse(t)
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
		methods := map[string]bool{}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || len(fd.Recv.List) != 1 {
				continue
			}
			rt := fd.Recv.List[0].Type
			if star, ok := rt.(*ast.StarExpr); ok {
				rt = star.X
			}
			if id, ok := rt.(*ast.Ident); ok && slices.Contains(rule.types, id.Name) {
				methods[fd.Name.Name] = true
			}
		}
		library := map[string]bool{}
		for typ, names := range skillSourceLibraryMethods {
			rt := skillSourceLibraryTypes()[typ]
			for _, n := range names {
				if _, ok := rt.MethodByName(n); !ok {
					t.Fatalf("%s has no method %s", typ, n)
				}
				library[n] = true
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := c.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); ok && imports[id.Name] != "" && id.Obj == nil {
				return true
			}
			name := sel.Sel.Name
			_, onIdent := sel.X.(*ast.Ident)
			inner, onField := sel.X.(*ast.SelectorExpr)
			switch {
			case methods[name] && onIdent:
			case slices.Contains(rule.hookFields, name) && onField && inner.Sel.Name == "sys":
			case slices.Contains(rule.fields, name) && onIdent:
			case library[name] && !methods[name] && !slices.Contains(rule.hookFields, name):
			default:
				t.Errorf("%s calls .%s, which is not a method of %v, a hook or a listed library method", rule.file, name, rule.types)
			}
			return true
		})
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
