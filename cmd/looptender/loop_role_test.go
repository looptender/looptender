package main

import (
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func TestInitRecordsACoordinatorsRoleAndShowsItsCurrentProvider(t *testing.T) {
	f := newSetupFixture(t)
	writeProjectFile(t, f, "go.mod")
	code, _, errOut := f.run(t, coordinatorArgs(f, "claude", "--display-name", "Example Notes · Coordinator 2 (Claude Code)"), "")
	if code != 0 {
		t.Fatalf("%d: %s", code, errOut)
	}
	cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	role, err := state.LoadLoopRole(cfg.Loop.StateDir)
	if err != nil || role == nil || role.Role != state.RoleCoordinator || role.Project != "Example Notes" || role.Number != 2 {
		t.Fatalf("role %+v %v", role, err)
	}
	if got := namingForConfig(cfg).DisplayName; got != "Example Notes · Coordinator 2 (Claude Code)" {
		t.Fatalf("on its first route: %q", got)
	}
	if got := namingOf(cfg.Loop, "", "codex").DisplayName; got != "Example Notes · Coordinator 2 (Codex)" {
		t.Fatalf("after a move to Codex: %q", got)
	}
	if raw, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, state.DisplayNameName)); !strings.Contains(string(raw), "Coordinator 2 (Claude Code)") {
		t.Fatalf("display-name.json changed: %s", raw)
	}

	for name, body := range map[string]string{"unknown version": `{"version":9,"role":"coordinator","project":"Other","number":1,"at":"2026-12-15T12:00:00Z"}`, "unreadable": "\x00"} {
		if err := os.WriteFile(filepath.Join(cfg.Loop.StateDir, state.LoopRoleName), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := namingOf(cfg.Loop, "", "codex").DisplayName; got != "Example Notes · Coordinator 2 (Claude Code)" {
			t.Fatalf("%s: the role was not read as unknown: %q", name, got)
		}
		if code, out, errOut := loopRoleStatus(cfg.Path()); code != 0 || !strings.Contains(out, "Coordinator 2 (Claude Code)") {
			t.Fatalf("%s: status %d %s %s", name, code, out, errOut)
		}
	}
}

func TestInitRecordsARoleWithoutANameAndNoneForATask(t *testing.T) {
	f := newSetupFixture(t)
	writeProjectFile(t, f, "go.mod")
	if code, _, errOut := f.run(t, coordinatorArgs(f, "claude", "--display-name", "Field notes lead"), ""); code != 0 {
		t.Fatalf("%d: %s", code, errOut)
	}
	cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if role, err := state.LoadLoopRole(cfg.Loop.StateDir); err != nil || role == nil || role.Role != state.RoleCoordinator || role.Project != "" || role.Number != 0 {
		t.Fatalf("role %+v %v", role, err)
	}
	if got := namingOf(cfg.Loop, "", "codex").DisplayName; got != "Field notes lead" {
		t.Fatalf("a name outside the rule was changed: %q", got)
	}

	task := newSetupFixture(t)
	if code, _, errOut := task.run(t, []string{"--non-interactive", "--name", "example-loop", "--agent", "claude", "--project", task.project, "--directory", task.destination, "--task", "A fictional task.", "--display-name", "Example Notes · Coordinator (Claude Code)"}, ""); code != 0 {
		t.Fatalf("%d: %s", code, errOut)
	}
	tcfg, err := config.Load(filepath.Join(task.destination, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(tcfg.Loop.StateDir, state.LoopRoleName)); !os.IsNotExist(err) {
		t.Fatalf("a task loop got a role record: %v", err)
	}
}

func TestOnlyNamingAndInitReadOrWriteTheLoopRole(t *testing.T) {
	allowed := map[string]bool{
		"internal/state/looprole.go":    true,
		"internal/displayname/role.go":  true,
		"cmd/looptender/loop_naming.go": true,
		"cmd/looptender/init.go":        true,
	}
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".git" || d.Name() == "testdata") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		ast.Inspect(file, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok {
				return true
			}
			switch id.Name {
			case "LoadLoopRole", "SaveLoopRole", "LoopRoleName", "LoopRole", "WithRole":
				if !allowed[rel] {
					t.Errorf("%s uses %s: the loop role is a display label only", rel, id.Name)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func loopRoleStatus(cfgPath string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(context.Background(), []string{"status", "--json", "-c", cfgPath}, &out, &errb)
	return code, out.String(), errb.String()
}
