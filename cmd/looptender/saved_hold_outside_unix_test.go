//go:build darwin || linux

package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/telegram"
)

func shutControls(t *testing.T, dir, how string) (open func()) {
	t.Helper()
	at := filepath.Join(dir, "control.lock")
	record := filepath.Join(dir, control.FileName)
	switch how {
	case "a record that is not JSON", "a folder for a record":
		if err := os.Rename(record, record+".kept"); err != nil {
			t.Fatal(err)
		}
		if how == "a folder for a record" {
			if err := os.Mkdir(record, 0o700); err != nil {
				t.Fatal(err)
			}
		} else {
			write(t, record, "{", 0o600)
		}
		return func() {
			if err := errors.Join(os.Remove(record), os.Rename(record+".kept", record)); err != nil {
				t.Error(err)
			}
		}
	case "not writable":
		if os.Geteuid() == 0 {
			t.Skip("root can open every file")
		}
		if err := os.Chmod(at, 0); err != nil {
			t.Fatal(err)
		}
		return func() { _ = os.Chmod(at, 0o600) }
	case "locked by another process":
		release, full := lockControls(t, dir), busyControlsWait
		busyControlsWait = 100 * time.Millisecond
		open := func() { release(); busyControlsWait = full }
		t.Cleanup(open)
		return open
	}
	t.Fatal(how)
	return nil
}

func lockControls(t *testing.T, dir string) (release func()) {
	t.Helper()
	held, err := lock.AcquireNamed(dir, lock.Control)
	if err != nil {
		t.Fatal(err)
	}
	return func() { _ = held.Release() }
}

func startsOf(t *testing.T, r *runningTurn) int {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(r.dir, "runs.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Count(raw, []byte(`"action":"wake"`))
}

func TestAHoldTheControlsCannotTakeIsSavedOutsideThem(t *testing.T) {
	for _, how := range []string{"not writable", "locked by another process"} {
		for _, command := range []string{"stop", "pause", "client stop", "client pause", "studio stop"} {
			t.Run(command+" "+how, func(t *testing.T) {
				r := newRunningTurn(t, state.Primary, codexStandIn)
				r.kill(t)
				open := shutControls(t, r.dir, how)
				defer func() { open() }()
				action, client := strings.CutPrefix(command, "client ")
				action, studio := strings.CutPrefix(action, "studio ")
				if client || studio {
					origin := map[bool]string{true: "studio"}[studio]
					rep, code := applyClientHoldFrom(t.Context(), r.reg, registeredID(t, r.reg), action, origin, "")
					if code != exitOK || rep.ControlSave != "confirmed" || len(rep.Issues) != 0 {
						t.Fatalf("%d %+v", code, rep)
					}
				} else if code, text := r.stop(action); code != exitOK || !strings.Contains(text, "saved outside them") {
					t.Fatalf("%d %s", code, text)
				}
				before := startsOf(t, r)
				if code, text := r.stop("tick"); code != exitFailed || !strings.Contains(text, "nothing was run") || !strings.Contains(text, filepath.Join(filepath.Base(r.dir), "control.lock")) {
					t.Errorf("%d %s", code, text)
				}
				if ctl := holdsOf(t, r.dir); ctl.Stop || ctl.Paused {
					t.Fatalf("%+v", ctl)
				}
				open()
				open = func() {}
				if code, text := r.stop("tick"); code != exitOK || startsOf(t, r) != before {
					t.Errorf("%d %s", code, text)
				}
				if ctl := holdsOf(t, r.dir); ctl.Stop != (action == "stop") || ctl.Paused != (action == "pause") {
					t.Errorf("%+v", ctl)
				}
				if code, text := r.stop("resume"); code != exitOK || !holdsOf(t, r.dir).Supervising() {
					t.Errorf("%d %s", code, text)
				}
				if found, err := holdsFor(r.cfg, mustLoad(t, r.cfg)); err != nil || len(found) != 0 {
					t.Errorf("%+v %v", found, err)
				}
			})
		}
	}
}

func TestAStopSavedOutsideTheControlsEndsTheRunningTurn(t *testing.T) {
	for _, how := range []string{"not writable", "locked by another process", "a record that is not JSON", "a folder for a record"} {
		for _, by := range []string{"stop --immediately", "client stop --immediately", "the next check"} {
			t.Run(by+" "+how, func(t *testing.T) {
				r := newRunningTurn(t, state.Primary, codexStandIn)
				defer shutControls(t, r.dir, how)()
				switch by {
				case "stop --immediately":
					if code, text := r.stop("stop", "--immediately"); code != exitOK {
						t.Errorf("%d %s", code, text)
					}
				case "client stop --immediately":
					if rep, code := applyClientHoldWith(t.Context(), r.reg, registeredID(t, r.reg), "stop", "", "", holdOptions{Now: true}); code != exitOK || rep.CarriedOut != "now" {
						t.Errorf("%d %+v", code, rep)
					}
				default:
					if code, text := r.stop("stop"); code != exitOK || r.phase(t) != runner.Running {
						t.Fatalf("%d %s", code, text)
					}
					r.stop("tick")
				}
				if r.phase(t) == runner.Running {
					t.Error("the turn still runs")
				}
			})
		}
	}
}

func TestAStopWaitsAShortTimeForBusyControls(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	time.AfterFunc(300*time.Millisecond, lockControls(t, r.dir))
	if code, text := r.stop("stop"); code != exitOK || !holdsOf(t, r.dir).Stop {
		t.Errorf("%d %s", code, text)
	}
	if h, _, err := loadSavedHold(r.cfg); h != nil || err != nil {
		t.Errorf("%+v %v", h, err)
	}
}

func TestAStopOfAConfigurationThatCannotBeReadIsSaved(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	good, err := os.ReadFile(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	forgetRecord(t, r.cfg)
	write(t, r.cfg, "loop: [\n", 0o600)
	if code, text := r.stop("stop"); code != exitOK || !holdsOf(t, r.dir).Stop || !strings.Contains(text, "the state folder the loop registry names for it is used") {
		t.Fatalf("%d %s", code, text)
	}
	write(t, r.cfg, string(good), 0o600)
	before := startsOf(t, r)
	if code, text := r.stop("tick"); code != exitOK || startsOf(t, r) != before || !holdsOf(t, r.dir).Stop {
		t.Errorf("%d %s", code, text)
	}
}

func TestAStopOfAFileThatIsNoLoopSavesNothing(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.cfg = filepath.Join(t.TempDir(), "absent.yaml")
	if code, text := r.stop("stop"); code != exitUsage || strings.Contains(text, "saved") {
		t.Errorf("%d %s", code, text)
	}
	if h, _, err := loadSavedHold(r.cfg); h != nil || err != nil {
		t.Errorf("%+v %v", h, err)
	}
}

func copyOfLoop(t *testing.T, r *runningTurn, name string) *runningTurn {
	t.Helper()
	root, err := canonicalFuturePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	again, beside := *r, *r.fixture
	again.fixture = &beside
	again.dir = filepath.Join(root, "state")
	again.cfg = filepath.Join(root, filepath.Base(r.cfg))
	if out, err := exec.Command("cp", "-Rp", r.dir, again.dir).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	write(t, again.cfg, strings.Replace(string(raw), "name: example-loop", "name: "+name, 1), 0o600)
	for _, name := range []string{"fallbacks.yaml", "prompt.md"} {
		if raw, err := os.ReadFile(filepath.Join(filepath.Dir(r.cfg), name)); err == nil {
			write(t, filepath.Join(root, name), string(raw), 0o600)
		}
	}
	nameStateDir(t, again.cfg, again.dir)
	return &again
}

func TestASavedStopHoldsALaterCopyAtAnotherPathUntilOneResume(t *testing.T) {
	r, _ := loopBelowALink(t)
	if code, text := r.stop("stop"); code != exitOK {
		t.Fatalf("%d %s", code, text)
	}
	_, file, err := loadSavedHold(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	moved := copyOfLoop(t, r, "example-loop")
	added, out, errs := registryRun(t, r.reg, "add", "-c", moved.cfg)
	real, _ := savedHoldKey(r.cfg)
	for _, want := range []string{real, file, "the same name", "resume -c " + commandQuote(moved.cfg)} {
		if added != exitOK || !strings.Contains(errs, want) {
			t.Errorf("registry add does not name %s: %d %s%s", want, added, out, errs)
		}
		if _, text := moved.stop("status"); !strings.Contains(text, want) {
			t.Errorf("status does not name %s: %s", want, text)
		}
	}
	before := startsOf(t, moved)
	if code, text := moved.stop("tick"); code != exitOK || !holdsOf(t, moved.dir).Stop || startsOf(t, moved) != before {
		t.Errorf("%d %s", code, text)
	}
	if _, text := moved.stop("status"); !strings.Contains(text, real) || !strings.Contains(text, "To end it") {
		t.Errorf("%s", text)
	}
	if code, text := moved.stop("resume"); code != exitOK || !holdsOf(t, moved.dir).Supervising() {
		t.Errorf("%d %s", code, text)
	}
	code, text := moved.stop("tick")
	if ctl := holdsOf(t, moved.dir); ctl.Stop {
		t.Errorf("the lifted stop came back: %d %s %+v", code, text, ctl)
	}
	if h, _, err := loadSavedHold(r.cfg); err != nil || h == nil {
		t.Errorf("the first configuration lost its saved stop: %+v %v", h, err)
	}
	if code, text := r.stop("stop"); code != exitOK {
		t.Fatalf("%d %s", code, text)
	}
	if moved.stop("tick"); !holdsOf(t, moved.dir).Stop {
		t.Error("a stop of a loop whose folder is not known leaves a loop of its name out")
	}
	if code, text := moved.stop("resume"); code != exitOK || heldNow(t, moved) {
		t.Errorf("one resume does not end it: %d %s", code, text)
	}
}

func TestASavedStopThatCannotBeReadHoldsTheLoopsItMayBeFor(t *testing.T) {
	r, _ := loopBelowALink(t)
	if code, text := r.stop("stop"); code != exitOK {
		t.Fatalf("%d %s", code, text)
	}
	_, file, err := loadSavedHold(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	moved, other := copyOfLoop(t, r, "example-loop"), copyOfLoop(t, r, "example-other")
	for _, at := range []*runningTurn{moved, other} {
		if code, out, errs := registryRun(t, r.reg, "add", "-c", at.cfg); code != exitOK {
			t.Fatal(out, errs)
		}
	}
	refused := func(at *runningTurn, args ...string) {
		t.Helper()
		if code, text := at.stop(args...); code != exitFailed || !strings.Contains(text, file) || !strings.Contains(text, "it may be for this loop") {
			t.Errorf("%v: %d %s", args, code, text)
		}
	}
	before := startsOf(t, moved) + startsOf(t, other)
	for _, content := range []string{"{\"version\":1}", "", "{"} {
		write(t, file, content, 0o600)
		refused(moved, "tick")
	}
	for _, args := range [][]string{{"resume"}, {"enable"}, {"start"}, {"status"}} {
		refused(moved, args...)
	}
	refused(other, "tick")
	refused(other, "resume")
	if _, text := moved.stop("doctor"); !strings.Contains(text, file) {
		t.Error(text)
	}
	if startsOf(t, moved)+startsOf(t, other) != before {
		t.Error("started")
	}
	if _, text := moved.stop("tick"); !strings.Contains(text, "Moving it away ends the stop or pause it held, for every loop") || !strings.Contains(text, "mv "+commandQuote(file)) {
		t.Error(text)
	}
	if code, out, errs := registryRun(t, r.reg, "add", "-c", r.cfg); code != exitOK {
		t.Fatal(out, errs)
	}
	for _, at := range []*runningTurn{moved, other} {
		refused(at, "tick")
		if _, text := at.stop("tick"); !strings.Contains(text, "stop -c "+commandQuote(r.cfg)) || strings.Contains(text, "mv ") {
			t.Error(text)
		}
	}
	if code, text := r.stop("stop"); code != exitOK || exists(file) {
		t.Fatalf("%d %s", code, text)
	}
	if heldNow(t, other) || !heldNow(t, moved) {
		t.Error("the printed command does not put the stop back")
	}
	resumed(t, moved)
	write(t, filepath.Join(filepath.Dir(file), "example.json"), "{", 0o600)
	_, text := moved.stop("tick")
	at := strings.Index(text, "mv ")
	if at < 0 {
		t.Fatal(text)
	}
	if out, err := exec.Command("sh", "-c", strings.TrimSpace(strings.SplitN(text[at:], "\n", 2)[0])).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if found, err := holdsFor(moved.cfg, mustLoad(t, moved.cfg)); err != nil || len(found) != 0 {
		t.Errorf("still held after the printed command: %+v %v", found, err)
	}
}

func stoppedOutside(t *testing.T, r *runningTurn) {
	t.Helper()
	open := shutControls(t, r.dir, "locked by another process")
	code, text := r.stop("stop")
	open()
	if h, _, err := loadSavedHold(r.cfg); code != exitOK || err != nil || h == nil || !h.Stop {
		t.Fatalf("%d %s %+v %v", code, text, h, err)
	}
}

func TestASavedStopHoldsACopyThatChecksAfterTheFirstPathWasResumed(t *testing.T) {
	for _, first := range []string{"settled", "resumed"} {
		t.Run(first, func(t *testing.T) {
			r := newRunningTurn(t, state.Primary, codexStandIn)
			r.kill(t)
			stoppedOutside(t, r)
			moved := copyOfLoop(t, r, "example-loop")
			if code, text := r.stop("tick"); code != exitOK || !holdsOf(t, r.dir).Stop {
				t.Fatalf("%d %s", code, text)
			}
			if first == "resumed" {
				if code, text := r.stop("resume"); code != exitOK || !holdsOf(t, r.dir).Supervising() {
					t.Fatalf("%d %s", code, text)
				}
				if found, err := holdsFor(r.cfg, mustLoad(t, r.cfg)); err != nil || len(found) != 0 {
					t.Errorf("the resumed loop is still held: %+v %v", found, err)
				}
			}
			before := startsOf(t, moved)
			if code, text := moved.stop("tick"); code != exitOK || !holdsOf(t, moved.dir).Stop || startsOf(t, moved) != before {
				t.Errorf("%d %s", code, text)
			}
			if code, text := moved.stop("resume"); code != exitOK || !holdsOf(t, moved.dir).Supervising() {
				t.Errorf("%d %s", code, text)
			}
			if err := overlaySavedHold(mustLoad(t, moved.cfg))(&control.File{}); err != nil {
				t.Error(err)
			}
			if stopIsSaved(mustLoad(t, moved.cfg)) {
				t.Error("held again after its resume")
			}
		})
	}
}

func movedLoop(t *testing.T, r *runningTurn, name string) *runningTurn {
	t.Helper()
	root, err := canonicalFuturePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(root, "project")
	if err := os.Rename(filepath.Dir(r.cfg), to); err != nil {
		t.Fatal(err)
	}
	again, beside := *r, *r.fixture
	again.fixture = &beside
	again.cfg = filepath.Join(to, filepath.Base(r.cfg))
	again.dir = filepath.Join(to, filepath.Base(r.dir))
	raw, err := os.ReadFile(again.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, again.cfg, strings.Replace(string(raw), "name: example-loop", "name: "+name, 1), 0o600)
	nameStateDir(t, again.cfg, again.dir)
	return &again
}

func TestASavedStopHoldsALoopThatWasMovedAndRenamed(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	if filepath.Dir(r.dir) != filepath.Dir(r.cfg) {
		t.Fatalf("%s is not beside %s", r.dir, r.cfg)
	}
	stoppedOutside(t, r)
	moved := movedLoop(t, r, "example-renamed")
	if _, text := moved.stop("status"); !strings.Contains(text, "this loop has the same state folder") {
		t.Error(text)
	}
	before := startsOf(t, moved)
	if code, text := moved.stop("tick"); !holdsOf(t, moved.dir).Stop || startsOf(t, moved) != before {
		t.Errorf("%d %s", code, text)
	}
}

func TestALoopMovedAfterItsResumeIsNotHeldAgain(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	stoppedOutside(t, r)
	r.stop("tick")
	if code, text := r.stop("resume"); code != exitOK {
		t.Fatalf("%d %s", code, text)
	}
	moved := movedLoop(t, r, "example-loop")
	if found, err := holdsFor(moved.cfg, mustLoad(t, moved.cfg)); err != nil || len(found) != 0 {
		t.Errorf("%+v %v", found, err)
	}
}

func TestAClientStopIsKeptUnderTheNameTheConfigurationHasNow(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	raw, err := os.ReadFile(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, r.cfg, strings.Replace(string(raw), "name: example-loop", "name: example-renamed", 1), 0o600)
	open := shutControls(t, r.dir, "locked by another process")
	code, out, text := runArgs("client", "stop", "--id", registeredID(t, r.reg), "--directory", r.reg, "--json")
	text += out
	open()
	h, _, err := loadSavedHold(r.cfg)
	if err != nil || h == nil || !h.named("example-renamed") || !h.named("example-loop") {
		t.Fatalf("%d %s %+v %v", code, text, h, err)
	}
	for _, name := range []string{"example-loop", "example-renamed"} {
		at := copyOfLoop(t, r, name)
		if found, err := holdsFor(at.cfg, mustLoad(t, at.cfg)); err != nil || len(found) != 1 {
			t.Errorf("%s: %+v %v", name, found, err)
		}
	}
}

func TestASavedStopLeavesALoopOfAnotherNameAlone(t *testing.T) {
	r, _ := loopBelowALink(t)
	r.stop("stop")
	other := copyOfLoop(t, r, "example-other")
	if found, err := holdsFor(other.cfg, mustLoad(t, other.cfg)); err != nil || len(found) != 0 {
		t.Errorf("%+v %v", found, err)
	}
	if other.stop("tick"); holdsOf(t, other.dir).Stop {
		t.Error("stopped")
	}
}

func TestWhatStandsWhereSavedHoldsAreKeptIsNamedWithACommand(t *testing.T) {
	r, _ := loopBelowALink(t)
	if code, text := r.stop("stop"); code != exitOK {
		t.Fatalf("%d %s", code, text)
	}
	_, file, err := loadSavedHold(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	at := filepath.Dir(file)
	if err := os.Rename(at, at+"-kept"); err != nil {
		t.Fatal(err)
	}
	write(t, at, "", 0o600)
	if code, out, errs := registryRun(t, r.reg, "add", "-c", r.cfg); code != exitOK {
		t.Fatal(out, errs)
	}
	code, text := r.stop("tick")
	if code != exitFailed || !strings.Contains(text, at+" is a file, not a folder") || !strings.Contains(text, "mv "+commandQuote(at)+" "+commandQuote(at+".aside")) {
		t.Errorf("%d %s", code, text)
	}
	if strings.Contains(text, filepath.Base(file)) {
		t.Errorf("names a file that is not there: %s", text)
	}
}

func TestALinkWrittenInOtherLettersIsTheSameLink(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	base, err := canonicalFuturePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real, err := canonicalFuturePath(r.fixture.dir)
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "projects")
	leadTo(t, link, real)
	other := filepath.Join(base, "PROJECTS")
	if !exists(other) {
		t.Skip("this file system tells the letters apart")
	}
	if loose, _ := looseLink(filepath.Join(link, filepath.Base(r.cfg)), filepath.Join(other, "state")); loose != "" {
		t.Errorf("%s is taken for another link", loose)
	}
	entry, ok := registeredEntry(filepath.Join(r.fixture.dir, strings.ToUpper(filepath.Base(r.cfg))))
	if !ok || !samePath(entry.StateDir, r.dir) {
		t.Errorf("%+v %v", entry, ok)
	}
}

func TestACheckReadsAHoldSavedAfterItsControls(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	cfg := mustLoad(t, r.cfg)
	f := holdsOf(t, r.dir)
	if err := overlaySavedHold(cfg)(&f); err != nil || f.Stop {
		t.Fatalf("%+v %v", f, err)
	}
	if _, _, err := saveHoldForLater(r.cfg, savedHold{Stop: true, heldLoop: heldLoopAt(r.cfg, cfg)}); err != nil {
		t.Fatal(err)
	}
	if err := overlaySavedHold(cfg)(&f); err != nil || !f.Stop {
		t.Errorf("%+v %v", f, err)
	}
	if !stopIsSaved(cfg) || !stopIsSaved(config.NotLoaded(r.cfg, cfg.Loop.Name, r.dir)) {
		t.Error("the saved stop is not seen")
	}
}

func unreadableForAHold(t *testing.T, r, other *runningTurn, how string) (open func()) {
	t.Helper()
	switch how {
	case "a folder that is not known":
		aside := setAside(t, r.dir)
		leadTo(t, r.dir, freshLoopFolder(t))
		return func() {
			if err := errors.Join(os.Remove(r.dir), os.Rename(aside, r.dir)); err != nil {
				t.Error(err)
			}
		}
	case "a configuration that names another loop":
		good, err := os.ReadFile(r.cfg)
		if err != nil {
			t.Fatal(err)
		}
		forgetRecord(t, r.cfg)
		raw, err := os.ReadFile(other.cfg)
		if err != nil {
			t.Fatal(err)
		}
		write(t, r.cfg, string(raw), 0o600)
		return func() { write(t, r.cfg, string(good), 0o600) }
	}
	return shutControls(t, r.dir, how)
}

func TestStudioAndTelegramSaveAHoldTheControlsCannotTake(t *testing.T) {
	for _, how := range []string{"a folder that is not known", "a configuration that names another loop", "a record that is not JSON"} {
		for _, action := range []string{"stop", "pause"} {
			for _, from := range []string{"Studio", "Telegram"} {
				t.Run(from+" "+action+" "+how, func(t *testing.T) {
					ownWritableHome(t)
					r := newRunningTurn(t, state.Primary, codexStandIn)
					r.kill(t)
					recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
					recordsStateFolder(t, r, r.dir)
					recordAsLoaded(t, r.cfg)
					other := copyOfLoop(t, r, "example-other")
					before := startsOf(t, r)
					open := unreadableForAHold(t, r, other, how)
					id := registeredID(t, r.reg)
					entry, _ := clientEntry(r.reg, id)
					card := func() telegram.LoopStatusItem {
						return readTelegramStatusItem(t.Context(), telegramPollConfig{RegistryDir: r.reg, DaemonQuery: inspectDaemon}, entry, time.Now())
					}
					shown := func() dockLoop {
						reader := &dockReader{directory: r.reg, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon, ctx: t.Context()}
						return reader.read(t.Context(), false).Loops[0]
					}
					if item, loop := card(), shown(); !item.CanStop || !item.CanPause || !slices.Contains(loop.Can, "stop") || !slices.Contains(loop.Can, "pause") {
						t.Errorf("not offered: %+v %q", item, loop.Can)
					}
					told := ""
					if from == "Studio" {
						c := r.studio(t)
						prep := c.prepareAs("example-session", dockKey(id), action, true)
						if prep.Preview == nil || !strings.Contains(strings.Join(reviewTexts(prep.Preview.Lines), "\n"), "is saved outside the loop's own controls") {
							t.Fatalf("%+v %+v", prep.Preview, prep.Result)
						}
						done := c.confirm("example-session", dockKey(id), action, prep.Preview.Form, holdOptions{})
						if done.Result == nil || done.Result.Outcome != "done" || !strings.Contains(done.Result.Text, "saved outside the loop's own controls") {
							t.Fatalf("%+v", done.Result)
						}
						told = done.Result.Text
					} else {
						rep, code := applyClientHoldFrom(t.Context(), r.reg, id, action, "telegram", "")
						if toast, text := formatTelegramHoldOutcome(action, rep, code); !strings.HasSuffix(toast, " saved") || !strings.Contains(text, "saved outside the loop's own controls") {
							t.Fatalf("%s: %s", toast, text)
						} else {
							told = text
						}
					}
					goesOn := action == "pause" || how != "a record that is not JSON"
					if strings.Contains(told, "goes on") != (goesOn && how != "a record that is not JSON") || strings.Contains(told, "The next check carries it out") == goesOn {
						t.Errorf("a turn that is running: %s", told)
					}
					item, loop := card(), shown()
					if item.Stop != (action == "stop") || item.Paused != (action == "pause") || item.CanStop == item.Stop || item.CanPause == item.Paused {
						t.Errorf("%+v", item)
					}
					if slices.Contains(loop.Can, action) || !strings.Contains(loop.Detail, "A "+action+" is saved outside its own controls") || loop.Waiting == nil || !strings.Contains(loop.Waiting.Reason, "A "+action+" is saved outside its own controls") {
						t.Errorf("%q %s %+v", loop.Can, loop.Detail, loop.Waiting)
					}
					if code, text := r.stop("tick"); code == exitOK {
						t.Errorf("%d %s", code, text)
					}
					other.stop("tick")
					if ctl := holdsOf(t, other.dir); ctl.Stop || ctl.Paused {
						t.Errorf("a loop nobody held is held: %+v", ctl)
					}
					open()
					if runs := r.phase(t) == runner.Running; runs != goesOn {
						t.Errorf("the turn runs: %v, after %s", runs, told)
					}
					r.stop("tick")
					if ctl := holdsOf(t, r.dir); ctl.Stop != (action == "stop") || ctl.Paused != (action == "pause") || startsOf(t, r) != before {
						t.Errorf("%+v, starts %d, before %d", ctl, startsOf(t, r), before)
					}
				})
			}
		}
	}
}

func TestACheckReadsAHoldSavedForAnotherLoop(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	peer := tickOptions(env{ctx: t.Context()}, mustLoad(t, r.cfg), false).PeerSavedHold
	if peer == nil {
		t.Fatal("a check does not look for holds saved for other loops")
	}
	cfg, f := mustLoad(t, r.cfg), holdsOf(t, r.dir)
	if err := peer(r.cfg, cfg, &f); err != nil || f.Stop {
		t.Fatalf("%+v %v", f, err)
	}
	if _, _, err := saveHoldForLater(r.cfg, savedHold{Stop: true, heldLoop: heldLoopAt(r.cfg, cfg)}); err != nil {
		t.Fatal(err)
	}
	if err := peer(r.cfg, cfg, &f); err != nil || !f.Stop {
		t.Fatalf("the saved stop is not seen: %+v %v", f, err)
	}
}
