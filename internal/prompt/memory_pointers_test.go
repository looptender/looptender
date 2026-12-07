package prompt

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

func TestComposeGoalCarriesMemoryDirAndLoopMemoryPointers(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(root, "loop-state")
	memDir := filepath.Join(root, "project-memory", "example-proj")
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		t.Fatal(err)
	}
	workFile := filepath.Join(memDir, "WORK.md")
	prevFile := filepath.Join(memDir, "PREV.md")
	decFile := filepath.Join(memDir, "decisions.md")
	for _, p := range []string{workFile, prevFile, decFile} {
		if err := os.WriteFile(p, []byte("SECRET_NEVER_READ_BY_LOOPTENDER\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	spec := control.GoalSpec{Title: "Fictional goal", ObjectiveRefs: []string{"o.md"}, AcceptanceRefs: []string{"a.md"}}
	if _, err := control.WriteGoal(stateDir, "example-loop", "", spec, "", 0); err != nil {
		t.Fatal(err)
	}
	if err := control.SaveMemoryDir(stateDir, control.MemoryDir{Path: memDir, By: "person", NamedAt: now, Baseline: control.MemoryDirStamp{ModTime: now}}); err != nil {
		t.Fatal(err)
	}
	if err := control.SaveDecisionsRecord(stateDir, control.DecisionsRecord{Path: decFile, By: "person", NamedAt: now, Baseline: control.DecisionsRecordStamp{ModTime: now}}); err != nil {
		t.Fatal(err)
	}

	loop := config.Loop{
		Name:       "example-loop",
		StateDir:   stateDir,
		PromptGoal: true,
		Memory:     &config.Memory{Version: 1, WorkFile: workFile, WorkID: "example_work", PreviousFile: &prevFile},
	}
	msg, err := ComposeGoal(loop, "Continue work.")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"memoryDir": "` + memDir + `"`,
		`"decisionsRecord": "` + decFile + `"`,
		`"memoryWork": "` + workFile + `"`,
		`"memoryWorkId": "example_work"`,
		`"memoryPrevious": "` + prevFile + `"`,
	} {
		if !strings.Contains(msg.Text, want) {
			t.Errorf("ComposeGoal missing %s\nfull:\n%s", want, msg.Text)
		}
	}
	if strings.Count(msg.Text, CortexFirstLine) != 1 || strings.Index(msg.Text, CortexFirstLine) > strings.Index(msg.Text, `"memoryDir"`) {
		t.Fatal("ComposeGoal lacks the Cortex-first line before the context")
	}
	if strings.Contains(CortexFirstLine, memDir) {
		t.Fatal("Cortex-first line names the path")
	}
	if !strings.Contains(CortexFirstLine, "index in memoryDir, then search the memory with cortex recall --query") || !strings.Contains(CortexFirstLine, "cortex_recall MCP tool") || strings.Contains(strings.ToLower(CortexFirstLine), "packet") {
		t.Fatalf("Cortex-first line is not index plus search: %q", CortexFirstLine)
	}
	if strings.Contains(msg.Text, "SECRET_NEVER_READ_BY_LOOPTENDER") {
		t.Fatal("ComposeGoal leaked file contents")
	}

	// Unsupported memoryDir (symlink) is withheld and flagged as unusable.
	symDir := filepath.Join(root, "sym-memory")
	if err := os.Symlink(memDir, symDir); err != nil {
		if runtime.GOOS == "windows" {
			return
		}
		t.Fatal(err)
	}
	if err := control.SaveMemoryDir(stateDir, control.MemoryDir{Path: symDir, By: "person", NamedAt: now, Baseline: control.MemoryDirStamp{ModTime: now}}); err != nil {
		t.Fatal(err)
	}
	msgSym, err := ComposeGoal(loop, "Continue work.")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(msgSym.Text, symDir) {
		t.Fatalf("ComposeGoal must not point at symlinked memoryDir: %s", msgSym.Text)
	}
	if !strings.Contains(msgSym.Text, `"memoryDirUnusable": "a project memory directory is configured but cannot be used (unsupported)"`) {
		t.Fatalf("expected memoryDirUnusable in goal context: %s", msgSym.Text)
	}
}

func TestPromptPointerObservationNeverOpensFiles(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "prompt.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	forbidden := map[string]bool{"Open": true, "OpenFile": true, "ReadFile": true, "ReadDir": true}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if fn.Name.Name != "ObserveSharedPointers" && fn.Name.Name != "PointerLines" && fn.Name.Name != "ComposeGoal" {
			continue
		}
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
}

// Without a project memory directory the Cortex-first line is not sent, so a
// loop that names none sends the same bytes as before.
func TestComposeGoalCortexFirstOnlyWithMemoryDir(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "loop-state")
	spec := control.GoalSpec{Title: "Fictional goal", ObjectiveRefs: []string{"o.md"}, AcceptanceRefs: []string{"a.md"}}
	if _, err := control.WriteGoal(stateDir, "example-loop", "", spec, "", 0); err != nil {
		t.Fatal(err)
	}
	msg, err := ComposeGoal(config.Loop{Name: "example-loop", StateDir: stateDir, PromptGoal: true}, "Continue work.")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(msg.Text, "Cortex first") {
		t.Fatal("Cortex-first line sent without a memory directory")
	}
}
