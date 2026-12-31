//go:build darwin || linux

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/telegram"
)

func quietLoop(t *testing.T) *runningTurn {
	t.Helper()
	ownWritableHome(t)
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	return r
}

func nameTheConfigurationOf(t *testing.T, r, other *runningTurn) (at *runningTurn, back func()) {
	t.Helper()
	good, err := os.ReadFile(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(other.cfg)
	if err != nil {
		t.Fatal(err)
	}
	forgetRecord(t, r.cfg)
	write(t, r.cfg, string(raw), 0o600)
	again := *r
	again.dir = other.dir
	return &again, func() {
		forgetRecord(t, r.cfg)
		write(t, r.cfg, string(good), 0o600)
	}
}

func heldNow(t *testing.T, r *runningTurn) bool {
	t.Helper()
	code, text := r.stop("tick")
	return strings.Contains(text, "nothing was run") || code == exitOK && holdsOf(t, r.dir).Stop
}

func TestAStopHoldsExactlyTheLoopThatWasStoppedUntilItIsResumed(t *testing.T) {
	r := quietLoop(t)
	bystander := copyOfLoop(t, r, "example-other")
	stoppedOutside(t, r)
	before := copyOfLoop(t, r, "example-loop")
	if !heldNow(t, r) {
		t.Error("the stopped loop is not held")
	}
	if heldNow(t, bystander) {
		t.Error("another loop is held")
	}
	if code, text := bystander.stop("resume"); code != exitOK || !holdsOf(t, r.dir).Stop {
		t.Errorf("the resume of another loop ended the stop: %d %s", code, text)
	}
	if code, text := r.stop("resume"); code != exitOK || heldNow(t, r) {
		t.Errorf("held after its resume: %d %s", code, text)
	}
	after := copyOfLoop(t, r, "example-loop")
	if heldNow(t, after) {
		t.Error("a project made after the resume is held")
	}
	if !heldNow(t, before) {
		t.Error("a copy made before the resume is not held")
	}
}

func TestAResumeOfTheLoopAFileNamesNowKeepsTheStopOfTheFirst(t *testing.T) {
	for _, settled := range []bool{false, true} {
		t.Run(map[bool]string{true: "in its controls", false: "not yet in its controls"}[settled], func(t *testing.T) {
			r := quietLoop(t)
			other := copyOfLoop(t, r, "example-other")
			stoppedOutside(t, r)
			if settled {
				r.stop("tick")
			}
			at, back := nameTheConfigurationOf(t, r, other)
			if code, text := at.stop("tick"); code != exitFailed || !strings.Contains(text, "is saved for example-loop") || !strings.Contains(text, "resume -c ") || holdsOf(t, other.dir).Stop {
				t.Errorf("%d %s", code, text)
			}
			code, text := at.stop("resume")
			if code != exitOK || !strings.Contains(text, "The stop saved for example-loop stays") || !strings.Contains(text, "resume -c "+commandQuote(r.cfg)) {
				t.Errorf("%d %s", code, text)
			}
			if code, text := at.stop("tick"); code != exitOK || strings.Contains(text, "nothing was run") {
				t.Errorf("the resumed loop is held: %d %s", code, text)
			}
			back()
			if !heldNow(t, r) {
				t.Error("the first loop is not held any more")
			}
			if code, text := r.stop("resume"); code != exitOK || heldNow(t, r) {
				t.Errorf("one resume does not end it: %d %s", code, text)
			}
		})
	}
}

func TestAResumeEndsAStopAlsoAfterItsFolderWasRestored(t *testing.T) {
	r := quietLoop(t)
	stoppedOutside(t, r)
	aside := setAside(t, r.dir)
	if out, err := exec.Command("cp", "-Rp", aside, r.dir).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if !heldNow(t, r) {
		t.Fatal("not held")
	}
	if code, text := r.stop("resume"); code != exitOK || strings.Contains(text, "stays") || heldNow(t, r) {
		t.Errorf("%d %s", code, text)
	}
}

func TestAStopStaysWithItsLoopWhenTheFileIsHeldForAnotherToo(t *testing.T) {
	r := quietLoop(t)
	stoppedOutside(t, r)
	early := copyOfLoop(t, r, "example-loop")
	other := copyOfLoop(t, r, "example-other")
	_, back := nameTheConfigurationOf(t, r, other)
	open := shutControls(t, other.dir, "locked by another process")
	code, text := r.stop("pause")
	open()
	if code != exitOK || !strings.Contains(text, "names example-other now, so this pause is for example-other") || !strings.Contains(text, "client pause --id") {
		t.Errorf("%d %s", code, text)
	}
	other.stop("tick")
	if ctl := holdsOf(t, other.dir); ctl.Stop || !ctl.Paused {
		t.Errorf("%+v", ctl)
	}
	if !heldNow(t, early) || holdsOf(t, early.dir).Paused {
		t.Errorf("%+v", holdsOf(t, early.dir))
	}
	back()
	if !heldNow(t, r) || !holdsOf(t, r.dir).Stop || holdsOf(t, r.dir).Paused {
		t.Errorf("%+v", holdsOf(t, r.dir))
	}
}

func TestAStopAtOnceReachesTheLoopAHeldFileNames(t *testing.T) {
	r := quietLoop(t)
	other := copyOfLoop(t, r, "example-other")
	stoppedOutside(t, r)
	at, _ := nameTheConfigurationOf(t, r, other)
	if code, text := at.stop("stop", "--immediately"); code != exitOK || !strings.Contains(text, "stop carried out now") || !holdsOf(t, other.dir).Stop || holdsOf(t, r.dir).Stop {
		t.Errorf("%d %s", code, text)
	}
}

func TestALoopMovedAndResumedThereIsNotHeldAgain(t *testing.T) {
	r := quietLoop(t)
	stoppedOutside(t, r)
	moved := movedLoop(t, r, "example-loop")
	if !heldNow(t, moved) {
		t.Fatal("not held after the move")
	}
	if code, text := moved.stop("resume"); code != exitOK || heldNow(t, moved) {
		t.Fatalf("%d %s", code, text)
	}
	again := movedLoop(t, moved, "example-loop")
	if heldNow(t, again) {
		t.Error("held again after a second move")
	}
	if later := copyOfLoop(t, again, "example-loop"); heldNow(t, later) {
		t.Error("a project made after the resume is held")
	}
}

func TestAMoveOfTheConfigurationKeepsAStopSavedMeanwhile(t *testing.T) {
	r := quietLoop(t)
	open := shutControls(t, r.dir, "locked by another process")
	r.stop("pause")
	open()
	r.stop("tick")
	_, file, err := loadSavedHold(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	held, err := holdSavedHolds(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(t.TempDir(), "looptender.yaml")
	done := make(chan error, 1)
	go func() { done <- carrySavedHold(t.Context(), r.cfg, to) }()
	time.Sleep(200 * time.Millisecond)
	h, _, err := loadSavedHold(r.cfg)
	if err != nil || h == nil {
		t.Fatal(h, err)
	}
	h.Stop, h.Settled = true, false
	if err := writeSavedHold(file, h); err != nil {
		t.Fatal(err)
	}
	held.Release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{r.cfg, to} {
		if h, _, err := loadSavedHold(path); err != nil || h == nil || !h.Stop || !h.Paused {
			t.Errorf("%s: %+v %v", path, h, err)
		}
	}
}

func TestStudioAndTelegramShowALoopHeldByAFileThatCannotBeRead(t *testing.T) {
	r := quietLoop(t)
	_, file, err := loadSavedHold(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	junk := filepath.Join(filepath.Dir(file), "example.json")
	write(t, junk, "{", 0o600)
	id := registeredID(t, r.reg)
	entry, _ := clientEntry(r.reg, id)
	reader := &dockReader{directory: r.reg, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon, ctx: t.Context()}
	for _, identifiers := range []bool{true, false} {
		l := reader.read(t.Context(), identifiers).Loops[0]
		if l.State == "supervising" || l.Phrase != "Held" || slices.Contains(l.Can, "resume") || !slices.Contains(l.Can, "stop") || l.Waiting == nil {
			t.Fatalf("%+v", l)
		}
		wants := []string{"example.json", "looptender status"}
		if identifiers {
			wants = []string{junk, "mv " + commandQuote(junk)}
		}
		for _, want := range wants {
			if !strings.Contains(l.Detail, want) || !strings.Contains(l.Waiting.Reason, want) {
				t.Errorf("%v: %q does not say %s", identifiers, l.Detail, want)
			}
		}
		if !identifiers && strings.Contains(l.Detail, filepath.Dir(junk)) {
			t.Errorf("names a folder: %s", l.Detail)
		}
	}
	item := readTelegramStatusItem(t.Context(), telegramPollConfig{RegistryDir: r.reg, DaemonQuery: inspectDaemon}, entry, time.Now())
	text, _ := telegram.FormatStatusMessage("example-device", []telegram.LoopStatusItem{item}, time.Now())
	if item.CanResume || !strings.Contains(text, "held") || !strings.Contains(text, "example.json") || !strings.Contains(text, "looptender status") || strings.Contains(text, filepath.Dir(junk)) {
		t.Errorf("%+v %s", item, text)
	}
	st := readClientStatus(t.Context(), r.reg, id, false, true, defaultStaleAfter, time.Now(), inspectDaemon)
	if st.Outcome != "partial" || !slices.Contains(st.Issues, savedHoldUnreadIssue) {
		t.Errorf("%s %q", st.Outcome, st.Issues)
	}
	if err := os.Remove(junk); err != nil {
		t.Fatal(err)
	}
	if l := reader.read(t.Context(), true).Loops[0]; l.Phrase == "Held" {
		t.Errorf("%+v", l)
	}
}

func TestStudioResumesALoopWhoseStopIsNotYetInItsControls(t *testing.T) {
	r := quietLoop(t)
	stoppedOutside(t, r)
	key := dockKey(registeredID(t, r.reg))
	c := r.studio(t)
	review := func() panelChangeReply { return c.prepareAs("example-session", key, "resume", true) }
	prep := review()
	if prep.Preview == nil || !strings.Contains(strings.Join(reviewTexts(prep.Preview.Lines), "\n"), "Resume clears: ") {
		t.Fatalf("%+v", prep)
	}
	open := shutControls(t, r.dir, "locked by another process")
	r.stop("pause")
	open()
	if done := c.confirm("example-session", key, "resume", prep.Preview.Form, holdOptions{}); done.Result == nil || done.Result.Outcome != "review_again" {
		t.Errorf("a pause nobody reviewed was lifted: %+v", done.Result)
	}
	stoppedOutside(t, r)
	prep = review()
	if prep.Preview == nil {
		t.Fatalf("%+v", prep.Result)
	}
	if done := c.confirm("example-session", key, "resume", prep.Preview.Form, holdOptions{}); done.Result == nil || done.Result.Outcome != "done" || !holdsOf(t, r.dir).Supervising() {
		t.Errorf("%+v %+v", done.Result, holdsOf(t, r.dir))
	}
}

func TestAReplySaysWhereTheStopIsAlsoWhenTheTurnWasEnded(t *testing.T) {
	ownWritableHome(t)
	r := newRunningTurn(t, state.Primary, codexStandIn)
	defer shutControls(t, r.dir, "locked by another process")()
	rep, code := applyClientHoldWith(t.Context(), r.reg, registeredID(t, r.reg), "stop", panelChangeOrigin, "", holdOptions{Now: true})
	if code != exitOK || rep.CarriedOut != "now" && !rep.TurnEnded {
		t.Fatalf("%d %+v", code, rep)
	}
	_, card := formatTelegramHoldOutcome("stop", rep, code)
	texts := []string{panelOutcome("stop", rep).Text, studioHoldOutcome("stop", rep, true).Text}
	if rep.TurnEnded {
		texts = append(texts, card)
	}
	for _, text := range texts {
		if !strings.Contains(text, "topped") || !strings.Contains(text, "saved outside the loop's own controls") {
			t.Errorf("%s", text)
		}
	}
}

func TestAStopFromStudioLeavesTheLoopTheFileNamesAlone(t *testing.T) {
	r := quietLoop(t)
	other := copyOfLoop(t, r, "example-other")
	if code, out, errs := registryRun(t, r.reg, "add", "-c", other.cfg); code != exitOK {
		t.Fatal(out, errs)
	}
	_, back := nameTheConfigurationOf(t, r, other)
	f, err := registry.Load(r.reg)
	if err != nil {
		t.Fatal(err)
	}
	id := f.Entries[slices.IndexFunc(f.Entries, func(e registry.Entry) bool { return e.Loop == "example-loop" })].ID
	if rep, code := applyClientHoldFrom(t.Context(), r.reg, id, "stop", "studio", ""); code != exitOK || rep.outside != outsideConfig {
		t.Fatalf("%d %+v", code, rep)
	}
	if heldNow(t, other) {
		t.Error("the loop the file names is held")
	}
	back()
	if !heldNow(t, r) {
		t.Error("the stopped loop is not held")
	}
}
