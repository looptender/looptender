//go:build darwin || linux

package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"os"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/report"
)

func exampleRepository(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "example-other")
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	return repo
}

func nameRepository(t *testing.T, path, repo string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := regexp.MustCompile(`repositories: .*`).ReplaceAllString(string(raw), "repositories: ["+repo+"]}")
	if edited == string(raw) {
		t.Fatalf("not edited:\n%s", raw)
	}
	write(t, path, edited, 0o600)
}

func TestAChangedConfigurationGetsNoPermissionNotice(t *testing.T) {
	for name, edit := range editsThatHideTheProject() {
		for _, changed := range []bool{false, true} {
			t.Run(name+map[bool]string{true: " after the edit", false: " before the edit"}[changed], func(t *testing.T) {
				f := newAwayFixture(t, awayT0)
				_, tg, cfg := f.permissionSetup(t, map[string]string{"int_example": bbPrompt("int_example", "git status --short")})
				f.afk(t, "--level", "routine", "--for", "2h", "--scope", "project:example-app")
				if changed {
					recordedBeforeAnEdit(t, f.cfg, f.stateDir, configChangedNote)
					edit(t, f, f.cfg)
				}
				awayPermissionTick(quietEnv(), cfg)
				asked := slices.ContainsFunc(tg.all(), func(s sentTelegram) bool { return strings.Contains(s.Text, "an agent asks permission") })
				if asked == changed {
					t.Errorf("asked %v: %+v", asked, tg.all())
				}
			})
		}
	}
}

func TestDecisionsOfARepositoryAChangedConfigurationNamesAreNotRead(t *testing.T) {
	for _, scope := range []string{"project:example-app", "loop:example-loop"} {
		for _, changed := range []bool{false, true} {
			t.Run(scope+map[bool]string{true: " changed", false: " unchanged"}[changed], func(t *testing.T) {
				f := newAwayFixture(t, awayT0)
				repo := exampleRepository(t)
				f.afk(t, "--scope", scope)
				named := repo
				if !changed {
					named = f.repo
				}
				awayJournal(t, f.cortexMemory(t, "example-named", named), "decisions/example.md")
				if changed {
					recordedBeforeAnEdit(t, f.cfg, f.stateDir, configChangedNote)
					nameRepository(t, f.cfg, repo)
				}
				awayNow = func() time.Time { return awayT0.Add(2 * time.Hour) }
				s := f.summary(t)
				if want := map[bool]int{true: 0, false: 1}[changed]; len(s.Decisions) != want || strings.Contains(strings.Join(s.Unread, " "), "its decisions were not read") != changed {
					t.Errorf("%+v %q", s.Decisions, s.Unread)
				}
			})
		}
	}
}

func TestANoticeOfALoopOfAnotherProjectGoesOutAtOnceAfterItsConfigurationChanged(t *testing.T) {
	for name, edit := range editsThatHideTheProject() {
		for _, kind := range []string{"await_user", "child_error"} {
			t.Run(kind+" "+name, func(t *testing.T) {
				f := newBatchFixture(t)
				dir := f.addProjectLoop(t, "example-other", "example-elsewhere")
				path := filepath.Join(f.dir, "example-other", "keepgoing.yaml")
				f.afk(t, "--scope", "project:example-app")
				r := reporter(quietEnv(), f.loadConfig(t, path))
				recordedBeforeAnEdit(t, path, dir, configChangedNote)
				edit(t, f, path)
				before := len(f.pushes())
				if err := r.Report(context.Background(), report.Event{Type: kind, Loop: "example-other", At: awayT0}); err != nil {
					t.Fatal(err)
				}
				if got := f.pushes()[before:]; len(got) != 1 || f.record(t).Digest.Held != 0 {
					t.Errorf("%q, %d withheld", got, f.record(t).Digest.Held)
				}
			})
		}
	}
}

func TestOnlyLoopsCertainlyInScopeCountForEveryLoopHeld(t *testing.T) {
	waiting := report.Event{Type: "await_user", At: awayT0, Data: map[string]any{"pendingInteraction": true}}
	for _, from := range []string{"a loop in scope", "the changed loop"} {
		t.Run(from, func(t *testing.T) {
			f := newAwayFixture(t, awayT0)
			f.useConfig(t, "")
			dir := f.addProjectLoop(t, "example-other", "example-elsewhere")
			path := filepath.Join(f.dir, "example-other", "keepgoing.yaml")
			tg := pairAwayTelegram(t, f)
			f.afk(t, "--level", "routine", "--for", "2h", "--scope", "project:example-app")
			if _, err := control.Update(f.stateDir, func(c *control.File) { c.Paused = from == "the changed loop" }); err != nil {
				t.Fatal(err)
			}
			cfg := f.loadConfig(t, map[string]string{"a loop in scope": f.cfg, "the changed loop": path}[from])
			recordedBeforeAnEdit(t, path, dir, configChangedNote)
			nameRepository(t, path, exampleRepository(t))
			before := len(tg.texts())
			awayForward(context.Background(), cfg, waiting)
			sent := tg.texts()[before:]
			if want := map[string]int{"a loop in scope": 1}[from]; len(sent) != want || want == 1 && !strings.Contains(sent[0], "every loop in scope is held") {
				t.Errorf("%q", sent)
			}
		})
	}
}

func TestAReplacedStateFolderDoesNotMakeTheProjectUncertain(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	recordedBeforeAnEdit(t, f.cfg, f.stateDir, configChangedNote)
	recordAsLoaded(t, f.cfg)
	own, err := canonicalFuturePath(f.stateDir)
	if err != nil {
		t.Fatal(err)
	}
	r := loadConfigRecord(f.cfg)
	r.StateFolder = own
	if err := r.save(f.cfg); err != nil {
		t.Fatal(err)
	}
	setAside(t, f.stateDir)
	leadTo(t, f.stateDir, freshLoopFolder(t))
	if _, changed := configChanged(mustLoad(t, f.cfg)); !changed {
		t.Fatal("the replaced folder is not noticed")
	}
	loops, err := awayLoops("")
	if err != nil || len(loops) != 1 || loops[0].unsure {
		t.Errorf("%+v %v", loops, err)
	}
	nameRepository(t, f.cfg, exampleRepository(t))
	if loops, err := awayLoops(""); err != nil || !loops[0].unsure {
		t.Errorf("%+v %v", loops, err)
	}
}

func TestTheNoticeOfALostStateFolderReachesTelegramUnderAProjectScope(t *testing.T) {
	for scope, want := range map[string]int{"project:example-app": 1, "loop:example-loop": 1, "loop:example-other": 0} {
		t.Run(scope, func(t *testing.T) {
			f := newAwayFixture(t, awayT0)
			f.addProjectLoop(t, "example-other", "example-elsewhere")
			tg := pairAwayTelegram(t, f)
			f.afk(t, "--level", "routine", "--for", "2h", "--scope", scope)
			before := len(tg.texts())
			for range 2 {
				noticeLostStateFolder(context.Background(), f.cfg, "example-loop", nil)
			}
			if sent := tg.texts()[before:]; len(sent) != want {
				t.Errorf("%q", sent)
			}
		})
	}
}

func TestAChangedLoopCountsForChannelsAndApprovals(t *testing.T) {
	f := newBatchFixture(t)
	f.afk(t, "--scope", "project:example-app")
	recordedBeforeAnEdit(t, f.cfg, f.stateDir, configChangedNote)
	nameRepository(t, f.cfg, exampleRepository(t))
	loops, err := awayLoops("")
	if err != nil {
		t.Fatal(err)
	}
	r := f.record(t)
	if got := awayUnusedReports(loops, r); len(got) != 1 {
		t.Errorf("channels %q", got)
	}
	c := unenrolledCoordinator(t)
	c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	asked := []awayLoopRef{{entry: registry.Entry{Loop: "example-local", StateDir: c.runtime}, unsure: true}}
	if got := awayApprovals(asked, r); got != 1 {
		t.Errorf("approvals %d", got)
	}
	if got := awayApprovals(asked, away.Record{Scope: []string{"loop:example-loop"}}); got != 0 {
		t.Errorf("approvals under a loop scope %d", got)
	}
}

func TestADigestDueInTheTurnThatChangedTheConfigurationGoesOut(t *testing.T) {
	f := newBatchFixture(t)
	tg := pairAwayTelegram(t, f)
	f.afk(t, "--scope", "project:example-app")
	cfg := f.loadConfig(t, f.cfg)
	recordedBeforeAnEdit(t, f.cfg, f.stateDir, configChangedNote)
	nameRepository(t, f.cfg, exampleRepository(t))
	before := len(tg.texts())
	awayNow = func() time.Time { return awayT0.Add(2 * time.Hour) }
	awayDigestTick(quietEnv(), cfg)
	if sent := tg.texts()[before:]; len(sent) != 1 || !strings.Contains(sent[0], "So far") {
		t.Errorf("%q", sent)
	}
}
