package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/pinneddir"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/testpath"
)

const exampleProjectGoalID = "goal_1234567890abcdef1234567890abcdef"

func exampleProjectGoal() control.ProjectGoal {
	at := time.Date(2030, 1, 5, 9, 30, 0, 0, time.UTC)
	return control.ProjectGoal{Version: 2, ID: exampleProjectGoalID, Project: "example-app", Revisions: []control.ProjectGoalRevision{
		{Revision: 1, RecordedAt: at, Surface: "terminal", Writer: "person", Goal: "PRIVATE-old", DoneWhen: "PRIVATE-test"},
		{Revision: 2, RecordedAt: at.Add(time.Hour), Surface: "studio", Writer: "person", Goal: "PRIVATE-new", Next: []control.ProjectGoalItem{
			{ID: "one", Text: "PRIVATE-ready", State: "ready"}, {ID: "two", Text: "PRIVATE-waiting", State: "waiting_person"}, {ID: "three", Text: "PRIVATE-done", State: "done"},
		}},
	}}
}

func putProjectGoal(t *testing.T, f agreementFixture, g control.ProjectGoal) {
	t.Helper()
	d, err := pinneddir.Open(f.projectDir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	source := "direct"
	if _, err := os.Stat(f.agreementPath()); err == nil {
		source = "agreement"
	}
	marker := projectGoalAdoption{Version: 1, Project: "example-app", ID: exampleProjectGoalID, InitialSource: source}
	for name, value := range map[string]any{control.GoalName: g, projectGoalMarker: marker} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.WriteFile(name, raw); err != nil {
			t.Fatal(err)
		}
	}
}

func projectGoalOutput(t *testing.T, code int, args ...string) string {
	t.Helper()
	actual, out, errs := runCLIForCortexInitTest(append([]string{"goal", "show"}, args...)...)
	if actual != code || strings.Contains(errs, "PRIVATE-") || (actual != 0 && out != "") {
		t.Fatalf("%v: exit %d, %q, %q", args, actual, out, errs)
	}
	return out
}

func TestProjectGoalDefaultAndAgreement(t *testing.T) {
	f := setupAgreementTest(t)
	out := projectGoalOutput(t, 0, "--project", f.repo)
	if !strings.Contains(out, "Using default") || !strings.Contains(out, projectGoalDefault) {
		t.Fatal(out)
	}
	for _, name := range []string{control.GoalName, projectGoalMarker, agreementFileName} {
		if _, err := os.Lstat(filepath.Join(f.projectDir, name)); !os.IsNotExist(err) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	code, _, errs := runCLIForCortexInitTest("project", "agreement", "set", "--slug", "example-app", "--preset", "local", "--goal", "PRIVATE-old", "--done-when", "PRIVATE-test")
	if code != 0 {
		t.Fatal(errs)
	}
	out = projectGoalOutput(t, 0, "--slug", "example-app", "--json")
	if !strings.Contains(out, `"source": "agreement"`) || strings.Contains(out, "PRIVATE-") || !strings.Contains(out, "2030-01-05T09:30:00Z") {
		t.Fatal(out)
	}
	out = projectGoalOutput(t, 0, "--slug", "example-app", "--private")
	if !strings.Contains(out, "PRIVATE-old") || !strings.Contains(out, "PRIVATE-test") {
		t.Fatal(out)
	}
	projectGoalOutput(t, exitFailed, "--slug", "example-app", "--previous")
	g := exampleProjectGoal()
	putProjectGoal(t, f, g)
	projectGoalOutput(t, 0, "--slug", "example-app")
	g.Revisions[0].Goal = "PRIVATE-conflict"
	putProjectGoal(t, f, g)
	projectGoalOutput(t, exitFailed, "--slug", "example-app", "--private")
	code, _, errs = runCLIForCortexInitTest("project", "agreement", "set", "--slug", "example-app", "--preset", "local")
	if code != 0 {
		t.Fatal(errs)
	}
	projectGoalOutput(t, exitFailed, "--slug", "example-app")
	if err := os.WriteFile(f.agreementPath(), []byte("PRIVATE-broken"), 0600); err != nil {
		t.Fatal(err)
	}
	projectGoalOutput(t, exitFailed, "--slug", "example-app")
}

func TestProjectGoalHistoryViews(t *testing.T) {
	f := setupAgreementTest(t)
	t.Chdir(f.repo)
	g := exampleProjectGoal()
	putProjectGoal(t, f, g)
	out := projectGoalOutput(t, 0, "--project", f.repo)
	if !strings.Contains(out, "1 ready, 1 waiting on you, 1 done") || !strings.Contains(out, "list not started") || strings.Contains(out, "PRIVATE-") {
		t.Fatal(out)
	}
	out = projectGoalOutput(t, 0, "--slug", "example-app", "--json")
	var view projectGoalView
	if json.Unmarshal([]byte(out), &view) != nil || view.ID != g.ID || view.Source != "recorded" || len(view.Revisions) != 2 || strings.Contains(out, "PRIVATE-") {
		t.Fatal(out)
	}
	out = projectGoalOutput(t, 0, "--slug", "example-app", "--private", "--previous")
	if !strings.Contains(out, "PRIVATE-old") || strings.Contains(out, "PRIVATE-new") {
		t.Fatal(out)
	}
	out = projectGoalOutput(t, 0, "--project", f.repo, "--private")
	if !strings.Contains(out, "PRIVATE-new") || !strings.Contains(out, "PRIVATE-waiting") {
		t.Fatal(out)
	}
	agreementByPerson = func() bool { return false }
	projectGoalOutput(t, exitFailed, "--slug", "example-app", "--private")
	projectGoalOutput(t, 0, "--slug", "example-app")
	for _, args := range [][]string{{"--slug", "missing"}, {"--slug", ""}, {"--previous"}, {"--slug", "example-app", "-c", "loop.yaml"}, {"--project", f.repo, "--slug", "example-app"}} {
		projectGoalOutput(t, exitUsage, args...)
	}
}

func TestProjectGoalRejectsDamagedSources(t *testing.T) {
	f := setupAgreementTest(t)
	g := exampleProjectGoal()
	putProjectGoal(t, f, g)
	path := filepath.Join(f.projectDir, control.GoalName)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"", string(raw) + "{}", strings.Repeat("x", control.GoalRecordLimit+1),
		strings.Replace(string(raw), `"version":2`, `"version":2,"version":2`, 1),
		strings.Replace(string(raw), `"version":2`, `"extra":1,"version":2`, 1),
		strings.Replace(string(raw), `"goal":"PRIVATE-new",`, "", 1),
		strings.Replace(string(raw), "example-app", "other-project", 1),
		strings.Replace(string(raw), "PRIVATE-new", strings.Repeat("x", 301), 1),
		strings.Replace(string(raw), `"revision":2`, `"revision":4`, 1),
		strings.Replace(string(raw), `"two"`, `"one"`, 1),
		strings.Replace(string(raw), "waiting_person", "unknown", 1),
		strings.Replace(string(raw), "person", "agent", 1),
	} {
		if err := os.WriteFile(path, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		projectGoalOutput(t, exitFailed, "--slug", "example-app")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	projectGoalOutput(t, exitFailed, "--slug", "example-app")
	putProjectGoal(t, f, g)
	marker := filepath.Join(f.projectDir, projectGoalMarker)
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	projectGoalOutput(t, exitFailed, "--slug", "example-app")
	putProjectGoal(t, f, g)
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".saved", path); err != nil {
		t.Skip(err)
	}
	projectGoalOutput(t, exitFailed, "--slug", "example-app")
}

func TestProjectGoalLeavesTwoLoopGoalsAndPromptsUnchanged(t *testing.T) {
	f := setupAgreementTest(t)
	type fixture struct {
		loop   config.Loop
		cfg    string
		before prompt.Message
		record []byte
	}
	var loops []fixture
	for _, name := range []string{"alpha", "beta"} {
		dir := filepath.Join(f.root, "loops", name)
		setup := setupFixture{root: f.root, project: f.repo, destination: dir}
		args := []string{"--non-interactive", "--agent", "claude", "--name", name, "--project", f.repo, "--directory", dir, "--task", "Verify " + name, "--with-goal"}
		if code, _, errOut := setup.run(t, args, ""); code != 0 {
			t.Fatal(errOut)
		}
		path := filepath.Join(dir, config.FileName)
		cfg, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		before, err := prompt.ComposeWake(cfg.Loop)
		if err != nil || before.GoalID == "" || !testpath.Named(before.Text, filepath.Join(dir, "task.md")) || !testpath.Named(before.Text, filepath.Join(f.projectDir, "memory")) {
			t.Fatalf("missing loop goal or project pointer: %v %s", err, before.Text)
		}
		record, err := os.ReadFile(filepath.Join(cfg.Loop.StateDir, control.GoalName))
		if err != nil {
			t.Fatal(err)
		}
		loops = append(loops, fixture{cfg.Loop, path, before, record})
	}
	putProjectGoal(t, f, exampleProjectGoal())
	projectGoalOutput(t, 0, "--slug", "example-app", "--private")
	for _, x := range loops {
		out := projectGoalOutput(t, 0, "-c", x.cfg)
		if out != fmt.Sprintf("goal: %s revision 1 (recorded; metadata only)\n", x.before.GoalID) {
			t.Fatal(out)
		}
		after, err := prompt.ComposeWake(x.loop)
		if err != nil || after.Text != x.before.Text || after.GoalID != x.before.GoalID || after.GoalRevision != 1 || strings.Contains(after.Text, "PRIVATE-") {
			t.Fatalf("loop prompt changed: %v", err)
		}
		record, err := os.ReadFile(filepath.Join(x.loop.StateDir, control.GoalName))
		if err != nil || !bytes.Equal(record, x.record) {
			t.Fatal("loop goal changed")
		}
	}
}

func TestOnlyGoalShowReadsProjectGoal(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == "testdata") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if rel == "internal/control/project_goal.go" || rel == "cmd/looptender/project_goal.go" {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				if strings.Contains(strings.ToLower(x.Name), "projectgoal") && !(rel == "cmd/looptender/goal.go" && x.Name == "showProjectGoal") {
					t.Errorf("%s uses %s outside goal show", rel, x.Name)
				}
			case *ast.BasicLit:
				if x.Kind == token.STRING && strings.Contains(x.Value, projectGoalMarker) {
					t.Errorf("%s reads the project goal marker", rel)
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

func TestProjectGoalAdoptionMarker(t *testing.T) {
	f := setupAgreementTest(t)
	g := exampleProjectGoal()
	g.Revisions[0].Goal = ""
	g.Revisions[0].DoneWhen = ""
	putProjectGoal(t, f, g)
	out := projectGoalOutput(t, 0, "--slug", "example-app", "--previous")
	if !strings.Contains(out, "Previous revision") || !strings.Contains(out, projectGoalDefault) {
		t.Fatal(out)
	}
	d, err := pinneddir.Open(f.projectDir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	raw, err := d.ReadFile(projectGoalMarker, 4096)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string][2]string{
		"wrong ID":             {g.ID, "goal_0123456789abcdef0123456789abcdef"},
		"wrong project":        {"example-app", "other-app"},
		"unknown key":          {`"version":1`, `"version":1,"extra":1`},
		"wrong version":        {`"version":1`, `"version":2`},
		"unknown source":       {"direct", "agent"},
		"empty adopted answer": {"direct", "agreement"},
	} {
		t.Run(name, func(t *testing.T) {
			changed := bytes.Replace(raw, []byte(change[0]), []byte(change[1]), 1)
			if bytes.Equal(raw, changed) {
				t.Fatal("marker unchanged")
			}
			if err := d.WriteFile(projectGoalMarker, changed); err != nil {
				t.Fatal(err)
			}
			projectGoalOutput(t, exitFailed, "--slug", "example-app")
		})
	}
}

func TestProjectGoalHistoryLimits(t *testing.T) {
	f := setupAgreementTest(t)
	g := exampleProjectGoal()
	last := g.Revisions[1]
	for i := len(last.Next); i < 12; i++ {
		last.Next = append(last.Next, control.ProjectGoalItem{ID: fmt.Sprintf("item-%d", i), Text: strings.Repeat("x", 160), State: "ready"})
	}
	last.Goal = strings.Repeat("x", 300)
	last.DoneWhen = strings.Repeat("y", 200)
	g.Revisions = g.Revisions[:1]
	for n := 2; n <= 128; n++ {
		last.Revision = uint64(n)
		last.RecordedAt = last.RecordedAt.Add(time.Minute)
		g.Revisions = append(g.Revisions, last)
	}
	putProjectGoal(t, f, g)
	projectGoalOutput(t, 0, "--slug", "example-app")
	last.Revision++
	g.Revisions = append(g.Revisions, last)
	putProjectGoal(t, f, g)
	projectGoalOutput(t, exitFailed, "--slug", "example-app")
	for name, change := range map[string]func(*control.ProjectGoalRevision){
		"non UTC": func(r *control.ProjectGoalRevision) { r.RecordedAt = r.RecordedAt.In(time.FixedZone("offset", 3600)) },
		"too many items": func(r *control.ProjectGoalRevision) {
			r.Next = append(last.Next, control.ProjectGoalItem{ID: "extra", Text: "another", State: "ready"})
		},
		"invalid item ID": func(r *control.ProjectGoalRevision) { r.Next[0].ID = "two words" },
		"untrimmed":       func(r *control.ProjectGoalRevision) { r.Goal = " padded" },
		"empty item":      func(r *control.ProjectGoalRevision) { r.Next[0].Text = "" },
		"long item":       func(r *control.ProjectGoalRevision) { r.Next[0].Text = strings.Repeat("x", 161) },
		"long done test":  func(r *control.ProjectGoalRevision) { r.DoneWhen = strings.Repeat("x", 201) },
	} {
		t.Run(name, func(t *testing.T) {
			bad := exampleProjectGoal()
			change(&bad.Revisions[1])
			putProjectGoal(t, f, bad)
			projectGoalOutput(t, exitFailed, "--slug", "example-app")
		})
	}
}

func TestProjectGoalAgreementWriterAndRegistryBinding(t *testing.T) {
	f := setupAgreementTest(t)
	a := buildAgreement("example-app", agreementAnswers{Preset: "standard"}, agreementNow(), agreementFromTerminal)
	if _, err := writeAgreement(f.projectDir, a, false); err != nil {
		t.Fatal(err)
	}
	out := projectGoalOutput(t, 0, "--slug", "example-app")
	if !strings.Contains(out, projectGoalDefault) || strings.Contains(out, "Agreement ·") {
		t.Fatal(out)
	}
	a.AnsweredBy = "agent"
	if _, err := writeAgreement(f.projectDir, a, false); err != nil {
		t.Fatal(err)
	}
	if f.show(t).Status != agreementStatusConfirmed {
		t.Fatal("test needs a matching confirmation digest")
	}
	projectGoalOutput(t, exitFailed, "--slug", "example-app")
	p, err := resolveCortexProject(f.repo, true, "", false)
	if err != nil {
		t.Fatal(err)
	}
	entry := p.Registry.Projects[p.RepoPath]
	entry.MemoryDir = filepath.Join(f.root, "other", "memory")
	p.Registry.Projects[p.RepoPath] = entry
	if err := saveCortexRegistry(p.ProjectsBase, p.Registry); err != nil {
		t.Fatal(err)
	}
	projectGoalOutput(t, exitUsage, "--slug", "example-app")
}
