//go:build unix

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

func (f *awayFixture) addProjectLoop(t *testing.T, name, project string) string {
	t.Helper()
	repo := filepath.Join(f.dir, project)
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	path, stateDir := f.addLoop(t, name)
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, strings.Replace(string(body), f.repo, repo, 1), 0o600)
	return stateDir
}

func enableAwayLoop(t *testing.T, stateDir string, change func(*control.File)) {
	t.Helper()
	if _, err := control.Update(stateDir, func(c *control.File) {
		c.Enabled = true
		if change != nil {
			change(c)
		}
	}); err != nil {
		t.Fatal(err)
	}
}

func (f *awayFixture) addNamedLoopIn(t *testing.T, folder, name, project string) string {
	t.Helper()
	repo := filepath.Join(f.dir, project)
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(f.dir, folder)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(body), "name: example-loop", "name: "+name, 1)
	text = strings.Replace(text, "fallbacks: fallbacks.yaml", "fallbacks: "+filepath.Join(f.dir, "fallbacks.yaml"), 1)
	text = strings.Replace(text, f.repo, repo, 1)
	path := filepath.Join(dir, "keepgoing.yaml")
	write(t, path, text, 0o600)
	cfg := f.loadConfig(t, path)
	if cfg.Loop.StateDir == f.stateDir {
		t.Fatal("the fixture config shares a state directory")
	}
	if err := os.MkdirAll(cfg.Loop.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Add(filepath.Join(f.dir, "registry"), cfg.Loop.Name, path, cfg.Loop.StateDir); err != nil {
		t.Fatal(err)
	}
	return cfg.Loop.StateDir
}

func TestALoopNameUsedInTwoProjectsIsRefusedAndASameProjectSuccessorIsCovered(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	old := f.addNamedLoopIn(t, "example-api-1", "example-coordinator", "example-api")
	enableAwayLoop(t, old, nil)
	code, out, errs := f.cmd("away", "phone-scope", "--scope", "loop:example-coordinator")
	if code != exitOK {
		t.Fatalf("save = %d %s %s", code, out, errs)
	}
	code, out, errs = f.cmd("afk", "--level", "quiet", "--for", "2h", "--scope", "all")
	if code != exitOK {
		t.Fatalf("afk --scope all = %d %s %s", code, out, errs)
	}
	if _, err := control.Update(old, func(c *control.File) { c.SupersededBy = "example-coordinator" }); err != nil {
		t.Fatal(err)
	}
	enableAwayLoop(t, f.addNamedLoopIn(t, "example-api-2", "example-coordinator", "example-api"), nil)
	r := f.record(t)
	loops, err := awayLoops("")
	if err != nil {
		t.Fatal(err)
	}
	covered := 0
	for _, l := range awayInScope(r, loops) {
		if l.entry.Loop == "example-coordinator" {
			covered++
		}
	}
	if covered != 2 {
		t.Fatalf("the same-project successor is not covered: %d", covered)
	}
	if code, out, errs := f.cmd("afk", "--level", "quiet", "--for", "2h", "--scope", "all"); code != exitOK {
		t.Fatalf("afk --scope all with a same-project successor = %d %s %s", code, out, errs)
	}
	enableAwayLoop(t, f.addNamedLoopIn(t, "example-web-1", "example-coordinator", "example-web"), nil)
	generation := f.record(t).Generation
	want := "these names are used in more than one project: example-coordinator (in example-api, example-web)"
	for _, args := range [][]string{
		{"afk", "--level", "quiet", "--for", "2h", "--scope", "all"},
		{"afk", "--level", "quiet", "--for", "2h", "--scope", "phone"},
		{"afk", "--level", "quiet", "--for", "2h", "--scope", "loop:example-coordinator"},
		{"away", "phone-scope", "--scope", "all"},
		{"away", "phone-scope", "--scope", "loop:example-coordinator"},
	} {
		code, out, errs := f.cmd(args...)
		if code != exitUsage || !strings.Contains(errs, want) || !strings.Contains(errs, "--scope project:NAME") {
			t.Errorf("%v = %d %s %s", args, code, out, errs)
		}
	}
	if f.record(t).Generation != generation {
		t.Fatal("a refused start changed the absence")
	}
	if code, out, errs := f.cmd("afk", "--level", "quiet", "--for", "2h", "--scope", "project:example-api"); code != exitOK {
		t.Fatalf("afk --scope project = %d %s %s", code, out, errs)
	}
}

func TestAfkScopeAllIsNamedAndFixedAtTheStart(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	enableAwayLoop(t, f.stateDir, nil)
	enableAwayLoop(t, f.addProjectLoop(t, "example-api-loop", "example-api"), nil)
	enableAwayLoop(t, f.addProjectLoop(t, "example-paused-loop", "example-api"), func(c *control.File) { c.Paused = true })
	enableAwayLoop(t, f.addProjectLoop(t, "example-old-loop", "example-old"), func(c *control.File) { c.Stop = true })
	enableAwayLoop(t, f.addProjectLoop(t, "example-done-loop", "example-old"), func(c *control.File) { c.Completed = true })
	enableAwayLoop(t, f.addProjectLoop(t, "example-replaced-loop", "example-app"), func(c *control.File) { c.SupersededBy = "example-loop" })
	f.addProjectLoop(t, "example-idle-loop", "example-app")
	code, out, errs := f.cmd("afk", "--level", "quiet", "--for", "2h", "--scope", "all")
	want := "all: 3 loops in 2 projects on this device, named and fixed now (a loop started later is covered only if it keeps one of these names, as a handoff successor that keeps its name does; away mode clears no hold or pause):\n" +
		"  example-api:\n" +
		"    example-api-loop (running)\n" +
		"    example-paused-loop (in scope, held: " + awayHoldText(away.HoldPaused) + ")\n" +
		"  example-app:\n" +
		"    example-loop (running)\n" +
		"left out: 4\n" +
		"    example-idle-loop (disabled)\n" +
		"    example-replaced-loop (superseded)\n" +
		"    example-done-loop (completed)\n" +
		"    example-old-loop (stopped)\n"
	if code != exitOK || !strings.HasPrefix(out, want) {
		t.Fatalf("afk --scope all = %d\n%s\nwant prefix\n%s%s", code, out, want, errs)
	}
	r := f.record(t)
	if strings.Join(r.Scope, ",") != "loop:example-api-loop,loop:example-loop,loop:example-paused-loop" || len(r.Projects) != 0 {
		t.Fatalf("scope = %v %v", r.Scope, r.Projects)
	}
	if ctl, _ := control.Load(f.stateDir); ctl.Paused || ctl.Stop {
		t.Fatal("away mode changed a loop's control")
	}
	enableAwayLoop(t, f.addProjectLoop(t, "example-later-loop", "example-app"), nil)
	loops, err := awayLoops("")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range loops {
		want := l.entry.Loop == "example-api-loop" || l.entry.Loop == "example-loop" || l.entry.Loop == "example-paused-loop"
		if got := r.InScope(l.key, l.entry.Loop); got != want {
			t.Errorf("%s in scope = %t", l.entry.Loop, got)
		}
	}
	code, out, _ = f.cmd("afk", "--scope", "all", "--scope", "project:example-app")
	if code != exitUsage || f.record(t).Generation != r.Generation {
		t.Fatalf("all with another scope = %d %s", code, out)
	}
}

func TestAnAgentCannotGoAwayForAllOrSetThePhoneScope(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	awayByPerson = func() bool { return false }
	for _, args := range [][]string{
		{"afk", "--scope", "all"},
		{"afk", "--scope", "phone"},
		{"away", "phone-scope", "--scope", "project:example-app"},
		{"away", "phone-scope", "--scope", "all"},
		{"away", "phone-scope", "--clear"},
	} {
		if code, _, errs := f.cmd(args...); code != exitFailed || !strings.Contains(errs, "refused") {
			t.Errorf("%v from an agent = %d %s", args, code, errs)
		}
	}
	if r, _ := away.Load(f.awayDir); r != nil {
		t.Fatalf("an agent started away mode: %+v", r)
	}
	if p, _ := away.LoadPhoneScope(f.awayDir); p != nil {
		t.Fatalf("an agent saved a phone scope: %+v", p)
	}
}

func TestThePhoneScopeIsSavedAtTheDeviceAndUsedAsSaved(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.addProjectLoop(t, "example-api-loop", "example-api")
	code, _, errs := f.cmd("afk", "--scope", "phone")
	if code != exitUsage || !strings.Contains(errs, "no phone scope is saved") {
		t.Fatalf("afk --scope phone with none saved = %d %s", code, errs)
	}
	if code, _, errs := f.cmd("away", "phone-scope", "--scope", "phone"); code != exitUsage || !strings.Contains(errs, "cannot be made from itself") {
		t.Fatalf("phone scope from itself = %d %s", code, errs)
	}
	if code, _, errs := f.cmd("away", "phone-scope", "--scope", "project:example-missing"); code != exitUsage || !strings.Contains(errs, "no registered loop matches") {
		t.Fatalf("phone scope naming nothing = %d %s", code, errs)
	}
	code, out, errs := f.cmd("away", "phone-scope", "--scope", "project:example-api", "--scope", "loop:example-loop")
	if code != exitOK || !strings.Contains(out, "phone scope saved: loop:example-loop, project:example-api") {
		t.Fatalf("save = %d %s %s", code, out, errs)
	}
	if code, out, _ := f.cmd("away", "status"); code != exitOK || !strings.Contains(out, "phone scope: loop:example-loop, project:example-api (saved ") {
		t.Fatalf("status = %s", out)
	}
	f.addProjectLoop(t, "example-new-loop", "example-new")
	code, out, errs = f.cmd("afk", "--level", "routine", "--for", "2h", "--scope", "phone")
	if code != exitOK || !strings.Contains(out, "the phone scope saved ") {
		t.Fatalf("afk --scope phone = %d %s %s", code, out, errs)
	}
	if r := f.record(t); strings.Join(r.Scope, ",") != "loop:example-loop,project:example-api" {
		t.Fatalf("scope = %v", r.Scope)
	}
	if code, out, _ := f.cmd("away", "phone-scope", "--clear"); code != exitOK || !strings.Contains(out, "phone scope cleared") {
		t.Fatalf("clear = %d %s", code, out)
	}
	if code, out, _ := f.cmd("away", "phone-scope"); code != exitOK || !strings.Contains(out, "none saved") {
		t.Fatalf("show = %d %s", code, out)
	}
	if code, out, _ := f.cmd("away", "status", "--json"); code != exitOK || strings.Contains(out, "phoneScopeUnreadable") {
		t.Fatalf("status with none saved = %d %s", code, out)
	}
	write(t, filepath.Join(f.awayDir, away.PhoneScopeName), "{", 0o600)
	if code, out, _ := f.cmd("away", "status", "--json"); code != exitOK || !strings.Contains(out, `"phoneScopeUnreadable": true`) {
		t.Fatalf("status with an unreadable phone scope = %d %s", code, out)
	}
}

func TestAfkScopeAllRefusesMoreLoopsThanAnAbsenceMayName(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	enableAwayLoop(t, f.stateDir, nil)
	for i := range away.MaxScopes {
		enableAwayLoop(t, f.addProjectLoop(t, fmt.Sprintf("example-loop-%02d", i), "example-api"), nil)
	}
	code, _, errs := f.cmd("afk", "--scope", "all")
	if code != exitUsage || !strings.Contains(errs, fmt.Sprintf("%d loops are current, more than the %d one absence may name", away.MaxScopes+1, away.MaxScopes)) {
		t.Fatalf("afk --scope all over the limit = %d %s", code, errs)
	}
	if r, err := away.Load(f.awayDir); err != nil || r != nil {
		t.Fatalf("an absence was written: %v %v", r, err)
	}
}

func TestAnUnknownProjectIsRefusedWithTheProjectsThatExist(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.addProjectLoop(t, "example-api-loop", "example-api")
	want := "the projects with a registered loop are example-api, example-app (a project is named after its repository's folder)"
	for _, args := range [][]string{
		{"afk", "--level", "routine", "--for", "2h", "--scope", "project:example-missing"},
		{"away", "phone-scope", "--scope", "project:example-missing"},
	} {
		code, _, errs := f.cmd(args...)
		if code != exitUsage || !strings.Contains(errs, "no registered loop matches project:example-missing; "+want) {
			t.Fatalf("%v = %d %s", args, code, errs)
		}
	}
	if r, _ := away.Load(f.awayDir); r != nil {
		t.Fatalf("away started: %+v", r)
	}
	if p, _ := away.LoadPhoneScope(f.awayDir); p != nil {
		t.Fatalf("phone scope saved: %+v", p)
	}
}

func TestAnUnknownProjectWithNoProjectsSaysSo(t *testing.T) {
	_, err := awayCheckScopes([]string{"project:example-missing"}, []awayLoopRef{{}}, nil)
	if !errors.Is(err, errAwayNoLoopMatches) || !strings.HasSuffix(err.Error(), "; no registered loop names a repository, so there is no project to name") {
		t.Fatalf("err = %v", err)
	}
}
