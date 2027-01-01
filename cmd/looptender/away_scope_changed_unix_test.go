//go:build darwin || linux

package main

import (
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"os"

	"github.com/looptender/looptender/internal/control"
)

func editsThatHideTheProject() map[string]func(t *testing.T, f *awayFixture, path string) {
	return map[string]func(t *testing.T, f *awayFixture, path string){
		"names another repository": func(t *testing.T, _ *awayFixture, path string) {
			other := filepath.Join(t.TempDir(), "example-other")
			if out, err := exec.Command("git", "init", "-q", other).CombinedOutput(); err != nil {
				t.Fatal(string(out))
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			edited := regexp.MustCompile(`repositories: .*`).ReplaceAllString(string(raw), "repositories: ["+other+"]")
			if edited == string(raw) {
				t.Fatalf("not edited:\n%s", raw)
			}
			write(t, path, edited, 0o600)
		},
		"does not parse": func(t *testing.T, _ *awayFixture, path string) { write(t, path, "loop: [\n", 0o600) },
		"deleted": func(t *testing.T, _ *awayFixture, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		},
	}
}

func TestAProjectScopeReportsALoopWhoseConfigurationChanged(t *testing.T) {
	for name, edit := range editsThatHideTheProject() {
		t.Run(name, func(t *testing.T) {
			f := newAwayFixture(t, awayT0)
			if code, out, errs := f.cmd("enable", "-c", f.cfg); code != exitOK {
				t.Fatal(out, errs)
			}
			tg := pairAwayTelegram(t, f)
			if code, out, errs := f.cmd("afk", "--level", "routine", "--for", "2h", "--scope", "project:example-app"); code != exitOK {
				t.Fatal(out, errs)
			}
			recordedBeforeAnEdit(t, f.cfg, f.stateDir, configChangedNote)
			edit(t, f, f.cfg)
			before := len(tg.texts())
			for range 2 {
				f.cmd("tick", "-c", f.cfg)
			}
			if ctl := holdsOf(t, f.stateDir); !ctl.AwaitingUser {
				t.Fatalf("not held: %+v", ctl)
			}
			if sent := tg.texts()[before:]; len(sent) != 1 || !strings.Contains(sent[0], "a loop is held because its configuration changed") || strings.Contains(sent[0], "example-loop") {
				t.Errorf("%q", sent)
			}
			if _, out, _ := f.cmd("back"); strings.Contains(out, "All clear") || !strings.Contains(out, "1 need") || !strings.Contains(out, "Could not read: example-loop: configuration") {
				t.Errorf("%s", out)
			}
		})
	}
}

func TestADigestCountsALoopWhoseConfigurationChanged(t *testing.T) {
	for name, edit := range editsThatHideTheProject() {
		t.Run(name, func(t *testing.T) {
			f := newBatchFixture(t)
			other, dir := f.addLoop(t, "example-other")
			f.afk(t, "--scope", "project:example-app")
			recordedBeforeAnEdit(t, other, dir, configChangedNote)
			edit(t, f, other)
			if _, err := control.Update(dir, func(ctl *control.File) { ctl.AwaitingUser = true }); err != nil {
				t.Fatal(err)
			}
			f.digestAt(t, 2*time.Hour)
			if got := f.digests(); len(got) != 1 || !strings.Contains(got[0], "1 need") || strings.Contains(got[0], "example-other") {
				t.Errorf("%q", got)
			}
		})
	}
}

func TestALoopScopeLeavesOutAnotherLoopWhoseConfigurationChanged(t *testing.T) {
	for name, edit := range editsThatHideTheProject() {
		t.Run(name, func(t *testing.T) {
			f := newBatchFixture(t)
			other, dir := f.addLoop(t, "example-other")
			f.afk(t, "--scope", "loop:example-loop")
			recordedBeforeAnEdit(t, other, dir, configChangedNote)
			edit(t, f, other)
			if _, err := control.Update(dir, func(ctl *control.File) { ctl.AwaitingUser = true }); err != nil {
				t.Fatal(err)
			}
			if _, out, _ := f.cmd("back"); strings.Contains(out, "example-other") || strings.Contains(out, "1 need") {
				t.Errorf("%s", out)
			}
		})
	}
}

func TestAChangedConfigurationGivesNoAwayStanding(t *testing.T) {
	for name, edit := range editsThatHideTheProject() {
		t.Run(name, func(t *testing.T) {
			f := newAwayFixture(t, awayT0)
			if code, out, errs := f.cmd("afk", "--level", "routine", "--for", "2h", "--scope", "project:example-app"); code != exitOK {
				t.Fatal(out, errs)
			}
			recordedBeforeAnEdit(t, f.cfg, f.stateDir, configChangedNote)
			edit(t, f, f.cfg)
			loops, err := awayLoops("")
			if err != nil || len(loops) != 1 {
				t.Fatalf("%+v %v", loops, err)
			}
			r := f.record(t)
			if len(awayInScope(r, loops)) != 0 {
				t.Error("the loop counts as covered for more than reports")
			}
			if loops[0].cfg != nil && awaySelfInScope(loops[0].cfg, r, loops) {
				t.Error("the loop passes the check that permission notices use")
			}
		})
	}
}
