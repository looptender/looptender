package main

import (
	"bytes"
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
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

func TestInitRecordsACoordinatorsRoleWhenTheStateFolderIsNew(t *testing.T) {
	for name, extra := range map[string][]string{
		"no display name":     nil,
		"custom display name": {"--display-name", "Field notes lead"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSetupFixture(t)
			writeProjectFile(t, f, "go.mod")
			code, _, errOut := f.run(t, coordinatorArgs(f, "claude", extra...), "")
			if code != 0 {
				t.Fatalf("%d: %s", code, errOut)
			}
			if strings.Contains(errOut, "role could not be recorded") {
				t.Fatalf("the role was not recorded: %s", errOut)
			}
			cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
			if err != nil {
				t.Fatal(err)
			}
			info, err := os.Lstat(cfg.Loop.StateDir)
			if err != nil || !info.IsDir() {
				t.Fatalf("state folder: %v", err)
			}
			if role, err := state.LoadLoopRole(cfg.Loop.StateDir); err != nil || role == nil || role.Role != state.RoleCoordinator {
				t.Fatalf("role %+v %v", role, err)
			}
		})
	}
}

func TestOnlyNamingAndInitReadOrWriteTheLoopRole(t *testing.T) {
	allowed := map[string]bool{
		"internal/state/looprole.go":     true,
		"internal/displayname/role.go":   true,
		"cmd/looptender/loop_naming.go":  true,
		"cmd/looptender/init.go":         true,
		"cmd/looptender/limits_place.go": true,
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

func TestEveryNameSurfaceShowsTheActiveRoutesProvider(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "xdg"))
	project := filepath.Join(root, "example")
	stateDir := filepath.Join(root, "loop", "state")
	for _, d := range []string{project, stateDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cli := filepath.Join(root, "not-installed")
	cfgPath := filepath.Join(root, "loop", "looptender.yaml")
	writeRoleFile(t, cfgPath, "version: 1\nloop:\n  name: example-coordinator\n  state_dir: state\n  adapter: claude\n  claude:\n    cli: "+cli+"\n    workdir: "+project+"\n  prompt_file: prompt.md\n  fallbacks: fallbacks.yaml\n  progress:\n    repositories: ["+project+"]\n")
	writeRoleFile(t, filepath.Join(root, "loop", "fallbacks.yaml"), "version: 1\ncandidates:\n  - id: codex-route\n    adapter: codex\n    codex:\n      cli: "+cli+"\n      workdir: "+project+"\n    probe: {kind: command, command: ["+cli+"]}\n")
	writeRoleFile(t, filepath.Join(root, "loop", "prompt.md"), "Coordinate the fictional example.\n")
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.SaveDisplayName(cfg.Loop.StateDir, "Example · Coordinator (Claude Code)", state.DisplayNameSet, time.Now()); err != nil {
		t.Fatal(err)
	}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	st.ActiveTarget = "codex-route"
	if err := state.Save(cfg.Loop.StateDir, st); err != nil {
		t.Fatal(err)
	}
	regDir := filepath.Join(root, "registry")
	entry, err := registry.Add(regDir, cfg.Loop.Name, cfgPath, cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	surfaces := func() map[string]string {
		got := map[string]string{}
		var out, errb bytes.Buffer
		if code := run(context.Background(), []string{"status", "--json", "-c", cfgPath}, &out, &errb); code != 0 {
			t.Fatalf("status %d %s", code, errb.String())
		}
		var s struct {
			Naming loopNaming `json:"naming"`
		}
		if err := json.Unmarshal(out.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		got["status"] = s.Naming.DisplayName
		if r := readClientStatus(context.Background(), regDir, entry.ID, false, true, time.Minute, time.Now(), inspectDaemon); r.Snapshot != nil && r.Snapshot.Naming != nil {
			got["client status"] = r.Snapshot.Naming.DisplayName
		}
		if in, err := buildLoopRoutePlanInput([]registry.Entry{entry}, dockKey(entry.ID), nil, time.Now()); err == nil {
			got["route plan"] = in.LoopName
		}
		for _, l := range (&panelChanges{registry: regDir}).studioCoordinatorLoops() {
			got["studio coordinators"] = l.label
			if !l.coordinator {
				t.Fatal("the loop stopped counting as a coordinator")
			}
		}
		return got
	}
	for _, tc := range []struct {
		name, record, want string
	}{
		{"no role record", "", "Example · Coordinator (Claude Code)"},
		{"a role record", `{"version":1,"role":"coordinator","project":"Example","number":1,"at":"2026-12-15T12:00:00Z"}`, "Example · Coordinator (Codex)"},
		{"an unknown version", `{"version":2,"role":"coordinator","project":"Example","number":1,"at":"2026-12-15T12:00:00Z"}`, "Example · Coordinator (Claude Code)"},
	} {
		path := filepath.Join(cfg.Loop.StateDir, state.LoopRoleName)
		os.Remove(path)
		if tc.record != "" {
			writeRoleFile(t, path, tc.record)
		}
		got := surfaces()
		for _, surface := range []string{"status", "client status", "route plan", "studio coordinators"} {
			if got[surface] != tc.want {
				t.Errorf("%s: %s shows %q, want %q", tc.name, surface, got[surface], tc.want)
			}
		}
	}
}

func writeRoleFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
