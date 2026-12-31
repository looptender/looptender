//go:build darwin || linux

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"golang.org/x/sys/unix"
)

func runPrinted(t *testing.T, text string) {
	t.Helper()
	commands := printedCommands(t, text)
	if len(commands) == 0 {
		t.Fatalf("no commands in %s", text)
	}
	for _, args := range commands {
		var out, errs bytes.Buffer
		if code := run(t.Context(), args, &out, &errs); code != exitOK {
			t.Fatalf("%q: %d %s %s", args, code, out.String(), errs.String())
		}
	}
}

func loopBelowALink(t *testing.T) (*runningTurn, string) {
	t.Helper()
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	real, err := canonicalFuturePath(r.fixture.dir)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := canonicalFuturePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(parent, "projects")
	leadTo(t, link, real)
	nameStateDir(t, r.cfg, filepath.Join(link, "state"))
	r.reg = filepath.Join(t.TempDir(), "registry")
	t.Setenv(registryDirEnv, r.reg)
	recordedBeforeAnEdit(t, r.cfg, filepath.Join(link, "state"), configChangedNote)
	recordAsLoaded(t, r.cfg)
	return r, link
}

func TestALinkAboveTheStateFolderHoldsALoopThatIsNotRegistered(t *testing.T) {
	r, link := loopBelowALink(t)
	before := folderContents(t, r.dir)
	reason := "goes through a link, " + link + ", to "
	for _, args := range [][]string{{"tick"}, {"status"}, {"start"}, {"doctor"}, {"resume"}} {
		code, text := r.stop(args...)
		if code == exitOK || !strings.Contains(text, reason) || !strings.Contains(text, "the loop is not registered") {
			t.Errorf("%v: %d %s", args, code, text)
		}
		if !strings.Contains(text, initCommandPrefix()+" registry add -c "+commandQuote(r.cfg)) {
			t.Errorf("%v prints no command: %s", args, text)
		}
	}
	if folderContents(t, r.dir) != before {
		t.Error("something was written in the folder")
	}
	if got := loadConfigRecord(r.cfg).StateFolder; got != "" {
		t.Errorf("learned %q", got)
	}
	_, text := r.stop("status")
	runPrinted(t, text)
	if code, text := r.stop("tick"); code != exitOK || holdsOf(t, r.dir).AwaitingUser {
		t.Errorf("%d %s", code, text)
	}
	if got, own := loadConfigRecord(r.cfg).StateFolder, filepath.Join(filepath.Dir(r.dir), "state"); !samePath(got, own) {
		t.Errorf("learned %q, want %q", got, own)
	}
}

func TestARegisteredOrRecordedFolderIsUsedWhenALinkAboveItIsChanged(t *testing.T) {
	for _, known := range []string{"registered", "recorded"} {
		t.Run(known, func(t *testing.T) {
			r, link := loopBelowALink(t)
			if known == "registered" {
				if code, out, errs := registryRun(t, r.reg, "add", "-c", r.cfg); code != exitOK {
					t.Fatal(out, errs)
				}
			} else {
				recordsStateFolder(t, r, filepath.Join(link, "state"))
			}
			other := newRunningTurn(t, state.Primary, codexStandIn)
			t.Setenv(registryDirEnv, r.reg)
			if err := os.Remove(link); err != nil {
				t.Fatal(err)
			}
			leadTo(t, link, other.fixture.dir)
			for _, args := range [][]string{{"tick"}, {"pause"}, {"stop"}, {"stop", "--immediately"}} {
				r.stop(args...)
			}
			if ctl := holdsOf(t, r.dir); !ctl.Stop || !ctl.Paused || !ctl.AwaitingUser {
				t.Errorf("%+v", ctl)
			}
			if ctl := holdsOf(t, other.dir); ctl.Stop || ctl.Paused || ctl.AwaitingUser {
				t.Errorf("the other loop was held: %+v", ctl)
			}
			if exists(filepath.Join(string(other.turn), "stop-request.json")) {
				t.Error("the other loop's turn was asked to stop")
			}
		})
	}
}

func TestALinkTheSystemKeepsNeverHoldsALoop(t *testing.T) {
	places := map[string][]string{"darwin": {"/tmp", "/var/tmp"}, "linux": {"/tmp", "/var/lock", "/var/run/lock"}}[runtime.GOOS]
	tried := 0
	for _, place := range places {
		if real, err := canonicalFuturePath(place); err != nil || real == place && place != "/tmp" || unix.Access(place, unix.W_OK) != nil {
			continue
		}
		tried++
		t.Run(place, func(t *testing.T) {
			dir, err := os.MkdirTemp(place, "looptender-test-")
			if err != nil {
				t.Skip(err)
			}
			t.Cleanup(func() { os.RemoveAll(dir) })
			if links := ownLinks(filepath.Join(dir, "state")); len(links) != 0 {
				t.Errorf("%q", links)
			}
			r := newRunningTurn(t, state.Primary, codexStandIn)
			r.kill(t)
			if out, err := os.ReadDir(r.dir); err != nil || len(out) == 0 {
				t.Fatal(err)
			}
			named := filepath.Join(dir, "state")
			if _, err := control.Update(named, func(f *control.File) { f.Enabled = true }); err != nil {
				t.Fatal(err)
			}
			nameStateDir(t, r.cfg, named)
			t.Setenv(registryDirEnv, filepath.Join(t.TempDir(), "registry"))
			forgetRecord(t, r.cfg)
			if f, replaced := replacedStateFolder(mustLoad(t, r.cfg), nil); replaced {
				t.Errorf("%s", f.where())
			}
			if code, text := r.stop("stop"); code != exitOK || !holdsOf(t, named).Stop {
				t.Errorf("%d %s", code, text)
			}
		})
	}
	if tried == 0 {
		t.Fatal("no folder to try")
	}
	if links := ownLinks(map[string]string{"darwin": "/var/run/example", "linux": "/var/run/example"}[runtime.GOOS]); len(links) != 0 {
		t.Errorf("%q", links)
	}
}

func TestAHeldLinkAboveTheStateFolderIsReportedOnce(t *testing.T) {
	r, _ := loopBelowALink(t)
	earlier := r.fixture.hooks.types()
	before := folderContents(t, r.dir)
	for range 3 {
		if code, text := r.stop("tick"); code != exitSkipped {
			t.Fatalf("%d %s", code, text)
		}
	}
	if sent := strings.TrimPrefix(r.fixture.hooks.types(), earlier); strings.Count(sent, "await_user") != 1 {
		t.Errorf("%q", sent)
	}
	if folderContents(t, r.dir) != before {
		t.Error("something was written in the folder")
	}
}

func TestAStopAndAPauseSavedWhileTheFolderIsNotKnownBothReachTheControls(t *testing.T) {
	r, _ := loopBelowALink(t)
	for _, args := range [][]string{{"stop", "--note", "example note"}, {"pause"}} {
		if code, text := r.stop(args...); code != exitOK || !strings.Contains(text, "is saved outside it") {
			t.Fatalf("%v: %d %s", args, code, text)
		}
	}
	if code, text := r.stop("status"); code != exitFailed || !strings.Contains(text, "a stop and pause is saved for this loop") {
		t.Errorf("%d %s", code, text)
	}
	if ctl := holdsOf(t, r.dir); ctl.Stop || ctl.Paused {
		t.Fatalf("%+v", ctl)
	}
	if code, out, errs := registryRun(t, r.reg, "add", "-c", r.cfg); code != exitOK {
		t.Fatal(out, errs)
	}
	if code, text := r.stop("tick"); code != exitOK {
		t.Errorf("%d %s", code, text)
	}
	if ctl := holdsOf(t, r.dir); !ctl.Stop || !ctl.Paused || ctl.Note != "example note" {
		t.Fatalf("%+v", ctl)
	}
	if code, text := r.stop("resume"); code != exitOK || !strings.Contains(text, "is kept: nothing runs") {
		t.Errorf("%d %s", code, text)
	}
	if ctl := holdsOf(t, r.dir); !ctl.Stop || !ctl.Paused || ctl.AwaitingUser {
		t.Errorf("%+v", ctl)
	}
	if code, text := r.stop("resume"); code != exitOK || strings.Contains(text, "is kept") || !holdsOf(t, r.dir).Supervising() {
		t.Errorf("%d %s", code, text)
	}
}

func TestASavedStopHoldsOnceTheFolderIsPutBack(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
	recordAsLoaded(t, r.cfg)
	aside := setAside(t, r.dir)
	leadTo(t, r.dir, freshLoopFolder(t))
	if code, text := r.stop("stop"); code != exitOK {
		t.Fatalf("%d %s", code, text)
	}
	if err := os.Remove(r.dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(aside, r.dir); err != nil {
		t.Fatal(err)
	}
	if code, text := r.stop("enable"); code != exitOK || !holdsOf(t, r.dir).Stop {
		t.Errorf("%d %s", code, text)
	}
}

func TestNothingStartsWhileTheSavedStopCannotBeRead(t *testing.T) {
	for _, content := range []string{"{", "{\"version\":1}", ""} {
		r, _ := loopBelowALink(t)
		if code, text := r.stop("stop"); code != exitOK {
			t.Fatalf("%d %s", code, text)
		}
		_, file, err := loadSavedHold(r.cfg)
		if err != nil {
			t.Fatal(err)
		}
		write(t, file, content, 0o600)
		if code, out, errs := registryRun(t, r.reg, "add", "-c", r.cfg); code != exitOK {
			t.Fatal(out, errs)
		}
		before := folderContents(t, r.dir)
		for _, args := range [][]string{{"tick"}, {"resume"}, {"enable"}, {"start"}} {
			if code, text := r.stop(args...); code != exitFailed || !strings.Contains(text, file) {
				t.Errorf("%v: %d %s", args, code, text)
			}
		}
		if folderContents(t, r.dir) != before {
			t.Error("something changed")
		}
		if code, text := r.stop("status"); code != exitFailed || !strings.Contains(text, file) {
			t.Errorf("%d %s", code, text)
		}
		if _, text := r.stop("doctor"); !strings.Contains(text, file) {
			t.Errorf("%s", text)
		}
		if code, text := r.stop("stop"); code != exitOK || !holdsOf(t, r.dir).Stop {
			t.Errorf("%d %s", code, text)
		}
		if code, text := r.stop("tick"); code != exitOK || !holdsOf(t, r.dir).Stop {
			t.Errorf("%d %s", code, text)
		}
	}
}

func TestAStopOverASavedFileThatCannotBeReadIsAStop(t *testing.T) {
	r, _ := loopBelowALink(t)
	r.stop("stop")
	_, file, err := loadSavedHold(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, file, "{", 0o600)
	if code, text := r.stop("pause"); code != exitOK {
		t.Fatalf("%d %s", code, text)
	}
	if h, _, err := loadSavedHold(r.cfg); err != nil || !h.Stop || !h.Paused {
		t.Errorf("%+v %v", h, err)
	}
	if kept, _ := filepath.Glob(file + ".unreadable-*"); len(kept) != 1 {
		t.Errorf("%q", kept)
	}
}

func TestTwoPathsToOneConfigurationShareItsSavedStop(t *testing.T) {
	r, _ := loopBelowALink(t)
	second := filepath.Join(t.TempDir(), "second.yaml")
	leadTo(t, second, r.cfg)
	first := r.cfg
	r.cfg = second
	if code, text := r.stop("stop"); code != exitOK || !strings.Contains(text, "is saved outside it") {
		t.Fatalf("%d %s", code, text)
	}
	r.cfg = first
	if code, text := r.stop("pause"); code != exitOK {
		t.Fatalf("%d %s", code, text)
	}
	if code, out, errs := registryRun(t, r.reg, "add", "-c", r.cfg); code != exitOK {
		t.Fatal(out, errs)
	}
	r.stop("tick")
	if ctl := holdsOf(t, r.dir); !ctl.Stop || !ctl.Paused {
		t.Errorf("%+v", ctl)
	}
}

func TestAMovedConfigurationKeepsItsSavedStop(t *testing.T) {
	r, _ := loopBelowALink(t)
	if code, text := r.stop("stop"); code != exitOK {
		t.Fatalf("%d %s", code, text)
	}
	to := t.TempDir()
	if code, text := r.stop("config", "move", "--to", to); code != exitOK {
		t.Fatalf("%d %s", code, text)
	}
	r.cfg = filepath.Join(to, filepath.Base(r.cfg))
	if h, _, err := loadSavedHold(r.cfg); err != nil || h == nil || !h.Stop {
		t.Fatalf("%+v %v", h, err)
	}
	if code, out, errs := registryRun(t, r.reg, "add", "-c", r.cfg); code != exitOK {
		t.Fatal(out, errs)
	}
	r.stop("tick")
	if !holdsOf(t, r.dir).Stop {
		t.Error("the stop is not in the loop's controls")
	}
}

func TestAClientStopOfALoopWhoseFolderIsNotKnownIsSaved(t *testing.T) {
	r := linkedLoop(t, false)
	id := registeredID(t, r.reg)
	if rep, code := applyClientHoldWith(t.Context(), r.reg, id, "stop", "", "", holdOptions{Now: true}); code != exitFailed || rep.ControlSave != "confirmed" || rep.TurnEnded || rep.TurnAsked {
		t.Errorf("%d %+v", code, rep)
	}
	if rep, code := applyClientHold(t.Context(), r.reg, id, "pause"); code != exitOK || rep.ControlSave != "confirmed" {
		t.Errorf("%d %+v", code, rep)
	}
	if h, _, err := loadSavedHold(r.cfg); err != nil || h == nil || !h.Stop || !h.Paused {
		t.Errorf("%+v %v", h, err)
	}
	if ctl := holdsOf(t, r.dir); ctl.Stop || ctl.Paused {
		t.Errorf("%+v", ctl)
	}
	if err := registry.Remove(r.reg, id); err != nil {
		t.Fatal(err)
	}
}

func TestAHoldIsSavedWhateverIsAtTheControlLock(t *testing.T) {
	put := map[string]func(t *testing.T, at string) error{
		"pipe":            func(_ *testing.T, at string) error { return unix.Mkfifo(at, 0o600) },
		"folder":          func(_ *testing.T, at string) error { return os.Mkdir(at, 0o700) },
		"link to nothing": func(_ *testing.T, at string) error { return os.Symlink(at+"-absent", at) },
		"link inside": func(t *testing.T, at string) error {
			write(t, filepath.Join(filepath.Dir(at), "plain"), "", 0o600)
			return os.Symlink("plain", at)
		},
		"link outside": func(t *testing.T, at string) error {
			out := filepath.Join(t.TempDir(), "plain")
			write(t, out, "", 0o600)
			return os.Symlink(out, at)
		},
	}
	for kind, place := range put {
		t.Run(kind, func(t *testing.T) {
			r := newRunningTurn(t, state.Primary, codexStandIn)
			r.kill(t)
			at := filepath.Join(r.dir, "control.lock")
			again := func() {
				if err := os.RemoveAll(at); err != nil {
					t.Fatal(err)
				}
				if err := place(t, at); err != nil {
					t.Fatal(err)
				}
			}
			again()
			if code, text := r.stop("stop"); code != exitOK || !holdsOf(t, r.dir).Stop {
				t.Errorf("%d %s", code, text)
			}
			again()
			if code, text := r.stop("pause"); code != exitOK || !holdsOf(t, r.dir).Paused {
				t.Errorf("%d %s", code, text)
			}
			if kept, _ := filepath.Glob(at + ".not-a-file-*"); len(kept) != 2 {
				t.Errorf("%q", kept)
			}
		})
	}
}

func TestACheckStartsNothingWhenTheControlLockCannotBeMovedAside(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	at := filepath.Join(r.dir, "control.lock")
	if err := os.Remove(at); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(at, 0o600); err != nil {
		t.Fatal(err)
	}
	defer lock.FailControlAsideForTest(errors.New("refused for this test"))()
	started := func() int64 {
		info, err := os.Stat(filepath.Join(r.dir, "runs.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	before := started()
	if code, text := r.stop("tick"); code != exitFailed || !strings.Contains(text, "nothing was run: the loop's controls cannot be saved") || !strings.Contains(text, at) {
		t.Errorf("%d %s", code, text)
	}
	if started() != before {
		t.Error("the check went on")
	}
	if code, text := r.stop("stop"); code != exitOK || !strings.Contains(text, "saved outside them") {
		t.Errorf("%d %s", code, text)
	}
	if code, text := r.stop("tick"); code != exitFailed || !strings.Contains(text, at+" is a pipe, not a file") {
		t.Errorf("%d %s", code, text)
	}
}

func TestStudioSavesAHoldWhenTheFolderIsNotKnown(t *testing.T) {
	for _, action := range []string{"stop", "pause"} {
		for _, every := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s every loop %v", action, every), func(t *testing.T) {
				r := linkedLoop(t, false)
				key := dockKey(registeredID(t, r.reg))
				if every {
					key = panelGroupKey
				}
				before := folderContents(t, r.dir)
				c := r.studio(t)
				prep := c.prepareAs("example-session", key, action, true)
				if prep.Preview == nil {
					t.Fatalf("%+v", prep.Result)
				}
				shown := strings.Join(reviewTexts(append(slices.Clone(prep.Preview.Lines), prep.Preview.Details...)), "\n")
				if !strings.Contains(shown, "saved outside") || !strings.Contains(shown, "does not know which folder holds") {
					t.Errorf("%s", shown)
				}
				done := c.confirm("example-session", key, action, prep.Preview.Form, holdOptions{})
				if done.Result == nil || !strings.Contains(done.Result.Text+strings.Join(done.Result.Lines, "\n"), "aved outside the loop's own controls") {
					t.Fatalf("%+v", done.Result)
				}
				if h, _, err := loadSavedHold(r.cfg); err != nil || h == nil || h.Stop != (action == "stop") || h.Paused != (action == "pause") {
					t.Fatalf("%+v %v", h, err)
				}
				if folderContents(t, r.dir) != before {
					t.Error("something was written in the folder the link leads to")
				}
				if code, text := r.stop("tick"); code != exitSkipped {
					t.Errorf("%d %s", code, text)
				}
				if again := c.prepareAs("example-session", panelGroupKey, action, true); again.Preview != nil || again.Result == nil || !strings.Contains(again.Result.Text, "1 is already "+panelGroupHeld[action]) {
					t.Errorf("%+v", again)
				}
			})
		}
	}
}

func TestStopAllStopsALoopWhoseFolderIsNotKnown(t *testing.T) {
	r := linkedLoop(t, false)
	other := newRunningTurn(t, state.Primary, codexStandIn)
	other.kill(t)
	t.Setenv(registryDirEnv, r.reg)
	if code, out, errs := registryRun(t, r.reg, "add", "-c", other.cfg); code != exitOK {
		t.Fatal(out, errs)
	}
	c := r.studio(t)
	prep := c.prepareAs("example-session", panelGroupKey, "stop", true)
	if prep.Preview == nil || strings.Contains(strings.Join(reviewTexts(prep.Preview.Lines), "\n"), "left out") {
		t.Fatalf("%+v", prep)
	}
	done := c.confirm("example-session", panelGroupKey, "stop", prep.Preview.Form, holdOptions{})
	if done.Result == nil || done.Result.Outcome != "partial" || strings.Contains(done.Result.Text, "left out") || !holdsOf(t, other.dir).Stop {
		t.Errorf("%+v", done.Result)
	}
	if h, _, err := loadSavedHold(r.cfg); err != nil || h == nil || !h.Stop {
		t.Errorf("%+v %v", h, err)
	}
}

func TestARecordedFolderIsNotTheOneALinkAboveItNowLeadsTo(t *testing.T) {
	r, other := newRunningTurn(t, state.Primary, codexStandIn), newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	real, err := canonicalFuturePath(r.fixture.dir)
	if err != nil {
		t.Fatal(err)
	}
	above := filepath.Join(real, "run")
	named := filepath.Join(above, "state")
	if err := errors.Join(os.Mkdir(above, 0o700), os.Rename(r.dir, named)); err != nil {
		t.Fatal(err)
	}
	nameStateDir(t, r.cfg, named)
	recordedBeforeAnEdit(t, r.cfg, named, configChangedNote)
	recordAsLoaded(t, r.cfg)
	recordsStateFolder(t, r, named)
	if err := os.Rename(above, above+"-aside"); err != nil {
		t.Fatal(err)
	}
	leadTo(t, above, other.fixture.dir)
	before := holdsOf(t, other.dir)
	if code, text := r.stop("tick"); code != exitSkipped || !strings.Contains(text, stateFolderNote) {
		t.Errorf("%d %s", code, text)
	}
	r.stop("stop", "--immediately")
	if after := holdsOf(t, other.dir); after.Stop != before.Stop || other.phase(t) != runner.Running || exists(filepath.Join(string(other.turn), "stop-request.json")) {
		t.Errorf("the other loop was changed: %+v", after)
	}
}
