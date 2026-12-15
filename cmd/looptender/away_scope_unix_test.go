//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/control"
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
	want := "all: 3 loops in 2 projects on this device, named and fixed now (a loop started later is not covered; away mode clears no hold or pause):\n" +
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
}
