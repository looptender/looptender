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

type decisionsSource struct {
	path string
	only string
}

func decisionsRecordFiles() []decisionsSource {
	cmd := filepath.Join("..", "..", "cmd", "looptender")
	return []decisionsSource{
		{path: "decisions_record.go"},
		{path: "memory_dir.go"},
		{path: "shared_rules_record.go"},
		{path: "feedback_records.go"},
		{path: filepath.Join(cmd, "decisions_record.go")},
		{path: filepath.Join(cmd, "shared_rules_record.go")},
		{path: filepath.Join(cmd, "feedback_records.go")},
		{path: filepath.Join(cmd, "init_decisions.go")},
		{path: filepath.Join(cmd, "init_decisions_create_unix.go")},
		{path: filepath.Join(cmd, "init_decisions_create_windows.go")},
		{path: filepath.Join(cmd, "memory_dir.go")},
		{path: filepath.Join(cmd, "init_memory_dir.go")},
		{path: filepath.Join(cmd, "cortex_check_turn_paths.go")},
		{path: filepath.Join("..", "prompt", "prompt.go"), only: "ComposeGoal"},
		{path: filepath.Join("..", "prompt", "prompt.go"), only: "composeGoal"},
		{path: filepath.Join("..", "prompt", "prompt.go"), only: "ComposeGoalPreview"},
		{path: filepath.Join("..", "prompt", "prompt.go"), only: "goalContextMessage"},
		{path: filepath.Join("..", "prompt", "prompt.go"), only: "ObserveSharedPointers"},
		{path: filepath.Join("..", "prompt", "prompt.go"), only: "PointerLines"},
		{path: filepath.Join("..", "handoff", "handoff.go"), only: "ComposeBrief"},
		{path: filepath.Join("..", "handoff", "handoff.go"), only: "composeBrief"},
	}
}

var decisionsAllowedRefs = map[string]bool{}

func init() {
	for _, r := range []string{
		"encoding/json.Marshal", "encoding/json.MarshalIndent", "encoding/json.Unmarshal", "encoding/json.NewEncoder",
		"errors.New", "errors.Is", "fmt.Errorf", "fmt.Fprintf", "fmt.Fprintln", "fmt.Sprintf",
		"flag.NewFlagSet", "flag.ContinueOnError", "flag.ErrHelp", "io.Discard",
		"io/fs.ErrNotExist", "io/fs.ModeSymlink", "io/fs.FileInfo",
		"os.Lstat", "os.MkdirAll", "os.ErrNotExist", "os.Getenv",
		"path/filepath.Join", "path/filepath.Dir", "path/filepath.Base", "path/filepath.Clean", "path/filepath.IsAbs", "path/filepath.Rel", "path/filepath.Separator",
		"strconv.QuoteToGraphic", "strings.HasPrefix", "strings.TrimPrefix", "io.Writer",
		"time.Time", "time.Now", "unicode.IsGraphic", "unicode/utf8.ValidString",
		"github.com/looptender/looptender/internal/config.Config", "github.com/looptender/looptender/internal/config.Load", "github.com/looptender/looptender/internal/config.Loop", "github.com/looptender/looptender/internal/config.DefaultPath", "github.com/looptender/looptender/internal/config.FileName",
		"github.com/looptender/looptender/internal/lock.AcquireNamed", "github.com/looptender/looptender/internal/lock.Control", "github.com/looptender/looptender/internal/lock.ErrHeld",
		"github.com/looptender/looptender/internal/registry.Load", "github.com/looptender/looptender/internal/prompt.DecisionsRecordObserver", "github.com/looptender/looptender/internal/prompt.MemoryDirObserver", "github.com/looptender/looptender/internal/prompt.SharedRulesRecordObserver", "github.com/looptender/looptender/internal/prompt.FeedbackRecordsObserver",
		"github.com/looptender/looptender/internal/userdir.Config", "github.com/looptender/looptender/internal/userdir.State",
	} {
		decisionsAllowedRefs[r] = true
	}
}

var decisionsScopedRefs = map[string]map[string]bool{
	"LoadDecisionsRecord":    {"github.com/looptender/looptender/internal/snapshot.OpenRecord": true, "io.ReadAll": true, "io.LimitReader": true},
	"LoadMemoryDir":          {"github.com/looptender/looptender/internal/snapshot.OpenRecord": true, "io.ReadAll": true, "io.LimitReader": true},
	"LoadSharedRulesRecord":  {"github.com/looptender/looptender/internal/snapshot.OpenRecord": true, "io.ReadAll": true, "io.LimitReader": true},
	"ClearDecisionsRecord":   {"github.com/looptender/looptender/internal/snapshot.Remove": true},
	"ClearMemoryDir":         {"github.com/looptender/looptender/internal/snapshot.Remove": true},
	"ClearSharedRulesRecord": {"github.com/looptender/looptender/internal/snapshot.Remove": true},
	"ClearFeedbackRecords":   {"github.com/looptender/looptender/internal/snapshot.Remove": true},
	"sharedRulesCommand":     {"strings.Replace": true},
	"LoadFeedbackRecords":    {"github.com/looptender/looptender/internal/snapshot.OpenRecord": true, "io.ReadAll": true, "io.LimitReader": true},
	"feedbackRecordsCommand": {"strings.Replace": true},
	"":                       {"path/filepath.EvalSymlinks": true, "os.Stat": true, "os.SameFile": true},
	"ComposeBrief": {
		"github.com/looptender/looptender/internal/prompt.Message":         true,
		"github.com/looptender/looptender/internal/prompt.WithoutAwayLine": true,
	},
	"composeBrief": {
		"bytes.Buffer": true, "strings.TrimRight": true, "strings.TrimSpace": true, "strings.Join": true,
		"github.com/looptender/looptender/internal/prompt.Message":      true,
		"github.com/looptender/looptender/internal/prompt.PointerLines": true,
		"github.com/looptender/looptender/internal/prompt.ComposeGoal":  true,
		"github.com/looptender/looptender/internal/prompt.ComposeWake":  true,
	},
	"planInitMemoryDir": {"strings.Join": true},
	"composeGoal":       {"strings.TrimRight": true},
	"createDecisionsRecordEmpty": {
		"os.OpenFile": true, "os.Remove": true, "os.SameFile": true, "os.O_WRONLY": true, "os.O_CREATE": true, "os.O_EXCL": true,
		"golang.org/x/sys/unix.Open": true, "golang.org/x/sys/unix.Openat": true, "golang.org/x/sys/unix.Close": true,
		"golang.org/x/sys/unix.O_RDONLY": true, "golang.org/x/sys/unix.O_WRONLY": true, "golang.org/x/sys/unix.O_DIRECTORY": true, "golang.org/x/sys/unix.O_NOFOLLOW": true,
		"golang.org/x/sys/unix.O_CLOEXEC": true, "golang.org/x/sys/unix.O_CREAT": true, "golang.org/x/sys/unix.O_EXCL": true, "strings.Split": true,
	},
}

var decisionsSamePackage = map[string][]string{
	"decisions_record.go":    {"writeAtomic", "decisionsLstat", "decisionsResolve", "decisionsStat", "decisionsSame", "decisionsSameUnder"},
	"shared_rules_record.go": {"writeAtomic", "validDecisionsRecordPath"},
	"feedback_records.go":    {"writeAtomic", "validDecisionsRecordPath"},
	"memory_dir.go":          {"writeAtomic", "memoryDirLstat", "memoryDirResolve", "validDecisionsRecordPath", "DecisionsRecordPathText", "DecisionsRecordUnder"},
	"cmd": {
		"bbThreadOf", "configDefault", "configFlagHelp", "registryDirectory", "supervisedBy", "when",
		"checkDecisionsRecordPath", "observeDecisionsRecord", "namedRecordLine", "decisionsForbiddenRoots", "decisionsForbiddenRootsFor", "createDecisionsRecordEmpty", "decideDecisionsCaller",
		"projectMemoryBaseDir", "underProjectMemory", "pathInForbiddenRoots", "checkMemoryDirPath", "memoryDirForbiddenRoots", "memoryDirForbiddenRootsFor", "observeMemoryDir",
		"pathInForbiddenRootsExcept", "observeSharedRulesRecord", "checkSharedRulesRecordPath", "sharedMemoryBaseDir", "underSharedMemory",
		"planInitFeedbackRecords", "initRecordFeedbackRecords", "feedbackRecordsOf", "feedbackRecordsLine", "feedbackRecordsShow",
		"lookupCortexForRepos", "formatCortexErr",
		"pathWithin",
	},
	"prompt.go": {"ComposeGoal", "composeGoal", "ComposeGoalPreview", "goalContextMessage", "WorkingAgreementObserver", "ObserveSharedPointers", "PointerLines", "DecisionsRecordObserver", "SharedRulesRecordObserver", "FeedbackRecordsObserver", "MemoryDirObserver", "decisionsRecordUnusable", "sharedRulesRecordUnusable", "feedbackRecordsUnusable", "memoryDirUnusable", "memoryWorkUnusable", "reviewLevelWakeLine", "AwayWakeLine",
		"lanesPolicy", "confirmedGoalText"},
	"handoff.go": {"composeBrief"},
}

var decisionsControlOthers = map[string]bool{
	"CheckOwner": true, "Load": true, "LoadGoal": true, "GoalSpec": true, "SupervisedLoopVar": true,
}

func decisionsControlOwn(t *testing.T) map[string]bool {
	t.Helper()
	own := map[string]bool{}
	for _, name := range []string{"decisions_record.go", "memory_dir.go", "shared_rules_record.go", "feedback_records.go"} {
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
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

func isLocalType(name string) bool {
	switch name {
	case "DecisionsRecord", "DecisionsRecordStamp", "DecisionsRecordObservation",
		"MemoryDir", "MemoryDirStamp", "MemoryDirObservation":
		return true
	}
	return false
}

func TestDecisionsRecordLoadedOnlyInCheckedFiles(t *testing.T) {
	assertLoaderOnlyInCheckedFiles(t, "LoadDecisionsRecord(")
}

func TestMemoryDirLoadedOnlyInCheckedFiles(t *testing.T) {
	assertLoaderOnlyInCheckedFiles(t, "LoadMemoryDir(",
		filepath.Join("..", "..", "cmd", "looptender", "agreement_delivery.go"),
		filepath.Join("..", "..", "cmd", "looptender", "cortex_recall.go"),
		filepath.Join("..", "..", "cmd", "looptender", "cortex_obligations.go"),
		filepath.Join("..", "..", "cmd", "looptender", "cortex_dedupe.go"),
		filepath.Join("..", "..", "cmd", "looptender", "cortex_import.go"),
		filepath.Join("..", "..", "cmd", "looptender", "init_context_import.go"),
		filepath.Join("..", "..", "cmd", "looptender", "studio_memory_imports.go"),
		filepath.Join("..", "..", "cmd", "looptender", "studio_memory.go"))
}

func TestCortexObligationsReaderIsOnlyTheCommand(t *testing.T) {
	found := nonTestReferences(t, "loadCortexObligations(", "walkCortexMarkdown(", "cortexDueCommand(", "cortexObligationCommand(", "cortexDueRun(")
	want := []string{
		"cortex.go:cortexDueCommand(", "cortex.go:cortexObligationCommand(", "cortex_dedupe.go:walkCortexMarkdown(", "cortex_import.go:walkCortexMarkdown(", "cortex_index.go:walkCortexMarkdown(",
		"cortex_obligations.go:cortexDueCommand(", "cortex_obligations.go:cortexDueRun(", "cortex_obligations.go:cortexObligationCommand(",
		"cortex_obligations.go:loadCortexObligations(", "cortex_obligations.go:walkCortexMarkdown(",
		"cortex_recall.go:walkCortexMarkdown(", "cortex_safe_write.go:walkCortexMarkdown(", "studio_memory_unread.go:walkCortexMarkdown(",
	}
	if strings.Join(found, " ") != strings.Join(want, " ") {
		t.Fatalf("obligations reader referenced from %v, want only %v", found, want)
	}
}

func nonTestReferences(t *testing.T, needles ...string) []string {
	t.Helper()
	var found []string
	filepath.WalkDir(filepath.Join("..", ".."), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		for _, needle := range needles {
			if strings.Contains(string(b), needle) {
				found = append(found, filepath.Base(path)+":"+needle)
			}
		}
		return nil
	})
	sort.Strings(found)
	return found
}

func TestCortexRecallReaderIsOnlyTheCommand(t *testing.T) {
	root := filepath.Join("..", "..")
	var found []string
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		for _, needle := range []string{"cortexRecallCommand(", "cortexRecallRun(", "acquireCortexRecall("} {
			if strings.Contains(string(b), needle) {
				found = append(found, filepath.Base(path)+":"+needle)
			}
		}
		return nil
	})
	sort.Strings(found)
	want := []string{"cortex.go:cortexRecallCommand(", "cortex_audit.go:acquireCortexRecall(", "cortex_index_propose.go:acquireCortexRecall(", "cortex_lesson.go:acquireCortexRecall(", "cortex_recall.go:acquireCortexRecall(", "cortex_recall.go:cortexRecallCommand(", "cortex_recall.go:cortexRecallRun("}
	if strings.Join(found, " ") != strings.Join(want, " ") {
		t.Fatalf("recall reader referenced from %v, want only %v", found, want)
	}
}

func assertLoaderOnlyInCheckedFiles(t *testing.T, needle string, readers ...string) {
	t.Helper()
	root := filepath.Join("..", "..")
	allowed := map[string]bool{}
	for _, r := range readers {
		p, _ := filepath.Abs(r)
		allowed[p] = true
	}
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
		if err != nil || !strings.Contains(string(b), needle) {
			return nil
		}
		if abs, _ := filepath.Abs(path); !allowed[abs] {
			found = append(found, path)
		}
		return nil
	})
	sort.Strings(found)
	if len(found) != 0 {
		t.Fatalf("%s called outside the checked files: %v", needle, found)
	}
}

func TestSharedRulesRecordLoadedOnlyInCheckedFiles(t *testing.T) {
	assertLoaderOnlyInCheckedFiles(t, "LoadSharedRulesRecord(")
}

func TestFeedbackRecordsLoadedOnlyInCheckedFiles(t *testing.T) {
	assertLoaderOnlyInCheckedFiles(t, "LoadFeedbackRecords(")
}
