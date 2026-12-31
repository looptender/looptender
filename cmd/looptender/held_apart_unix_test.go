//go:build darwin || linux

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/telegram"
)

func registerLoop(t *testing.T, r, other *runningTurn) registry.Entry {
	t.Helper()
	t.Setenv(registryDirEnv, r.reg)
	if code, out, errs := registryRun(t, r.reg, "add", "-c", other.cfg); code != exitOK {
		t.Fatal(out, errs)
	}
	f, err := registry.Load(r.reg)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(f.Entries, func(e registry.Entry) bool { return e.ConfigPath == other.cfg })
	if i < 0 {
		t.Fatalf("%s is not registered: %+v", other.cfg, f.Entries)
	}
	return f.Entries[i]
}

func shownFor(t *testing.T, reg string, entry registry.Entry) (studio dockLoop, long, card string) {
	t.Helper()
	at := func(identifiers bool) dockLoop {
		reader := &dockReader{directory: reg, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon, ctx: t.Context()}
		loops := reader.read(t.Context(), identifiers).Loops
		i := slices.IndexFunc(loops, func(l dockLoop) bool { return l.Key == dockKey(entry.ID) })
		if i < 0 {
			t.Fatalf("%s is not shown", entry.ID)
		}
		return loops[i]
	}
	item := readTelegramStatusItem(t.Context(), telegramPollConfig{RegistryDir: reg, DaemonQuery: inspectDaemon}, entry, time.Now())
	card, _ = telegram.FormatStatusMessage("example-device", []telegram.LoopStatusItem{item}, time.Now())
	return at(false), at(true).Detail, card
}

func TestAStopLeavesASeparateLoopOfTheSameNameAlone(t *testing.T) {
	for _, registered := range []bool{true, false} {
		for _, first := range []string{"while the stop holds", "after the resume"} {
			t.Run(map[bool]string{true: "registered", false: "not registered"}[registered]+" checked "+first, func(t *testing.T) {
				r := quietLoop(t)
				other := copyOfLoop(t, r, "example-loop")
				if registered {
					registerLoop(t, r, other)
				} else {
					time.Sleep(100 * time.Millisecond)
				}
				stoppedOutside(t, r)
				if first == "after the resume" {
					r.stop("tick")
					if code, text := r.stop("resume"); code != exitOK {
						t.Fatal(text)
					}
				} else if later := copyOfLoop(t, r, "example-loop"); !heldNow(t, later) {
					t.Error("a copy made while the loop is stopped is not held")
				}
				if heldNow(t, other) {
					t.Error("the separate loop is held")
				}
				if first == "while the stop holds" && !heldNow(t, r) {
					t.Error("the stopped loop is not held")
				}
				other = movedLoop(t, other, "example-loop")
				if heldNow(t, other) {
					t.Error("the separate loop is held after a move")
				}
				stoppedOutside(t, r)
				if heldNow(t, other) || !heldNow(t, r) {
					t.Error("a second stop does not hold exactly the stopped loop")
				}
			})
		}
	}
}

func TestALoopThatMayBeACopyIsHeldWithTheReasonUntilOneResume(t *testing.T) {
	r := quietLoop(t)
	stoppedOutside(t, r)
	copied := copyOfLoop(t, r, "example-loop")
	entry := registerLoop(t, r, copied)
	for _, when := range []string{"before its check", "after its check"} {
		l, detail, card := shownFor(t, r.reg, entry)
		if l.State != "stopped" {
			t.Errorf("%s: %+v", when, l)
		}
		for _, text := range []string{l.Detail, detail, card} {
			if !strings.Contains(text, "a loop of the same name") || !strings.Contains(text, "One resume here ends that") {
				t.Errorf("%s: %s", when, text)
			}
		}
		if !strings.Contains(detail, r.cfg) || strings.Contains(l.Detail+card, filepath.Dir(r.cfg)) {
			t.Errorf("%s: %s %s", when, detail, card)
		}
		if !heldNow(t, copied) {
			t.Fatal("not held")
		}
	}
	if code, text := copied.stop("resume"); code != exitOK || heldNow(t, copied) {
		t.Errorf("held after its resume: %d %s", code, text)
	}
	if !heldNow(t, r) {
		t.Error("the resume of the copy ended the stop of the first loop")
	}
	stoppedOutside(t, r)
	if heldNow(t, copied) {
		t.Error("a later stop holds the copy again")
	}
}

func TestAStopForTheLoopAFileNamedLeavesItsRegisteredLoopAlone(t *testing.T) {
	r := quietLoop(t)
	other := copyOfLoop(t, r, "example-other")
	_, back := nameTheConfigurationOf(t, r, other)
	open := shutControls(t, other.dir, "locked by another process")
	code, text := r.stop("stop")
	open()
	if code != exitOK || !strings.Contains(text, "example-loop, is not held by it") {
		t.Fatalf("%d %s", code, text)
	}
	if !heldNow(t, other) {
		t.Error("the stopped loop is not held")
	}
	back()
	if code, text := r.stop("tick"); code != exitOK || strings.Contains(text, "nothing was run") || holdsOf(t, r.dir).Stop {
		t.Errorf("the registered loop is held: %d %s", code, text)
	}
	stoppedOutside(t, r)
	if code, text := other.stop("resume"); code != exitOK || heldNow(t, other) || !heldNow(t, r) {
		t.Errorf("%d %s", code, text)
	}
	if code, text := r.stop("resume"); code != exitOK || heldNow(t, r) {
		t.Errorf("%d %s", code, text)
	}
}

func TestOnlyAResumeOfTheStoppedLoopEndsTheStopForItsCopies(t *testing.T) {
	r := quietLoop(t)
	stoppedOutside(t, r)
	copied := copyOfLoop(t, r, "example-loop")
	away := t.TempDir()
	for _, from := range []string{r.cfg, r.dir} {
		if err := os.Rename(from, filepath.Join(away, filepath.Base(from))); err != nil {
			t.Fatal(err)
		}
	}
	if code, text := copied.stop("resume"); code != exitOK || heldNow(t, copied) {
		t.Fatalf("%d %s", code, text)
	}
	for _, to := range []string{r.cfg, r.dir} {
		if err := os.Rename(filepath.Join(away, filepath.Base(to)), to); err != nil {
			t.Fatal(err)
		}
	}
	if later := copyOfLoop(t, r, "example-loop"); !heldNow(t, later) {
		t.Error("a copy of the stopped loop is not held")
	}
	if !heldNow(t, r) {
		t.Error("the stopped loop is not held")
	}
}

func TestAMovedLoopThatWasResumedIsNotHeldBackAtItsFirstPath(t *testing.T) {
	r := quietLoop(t)
	stoppedOutside(t, r)
	first := filepath.Dir(r.cfg)
	moved := movedLoop(t, r, "example-loop")
	if code, text := moved.stop("resume"); code != exitOK {
		t.Fatal(text)
	}
	if err := os.Rename(filepath.Dir(moved.cfg), first); err != nil {
		t.Fatal(err)
	}
	nameStateDir(t, r.cfg, r.dir)
	forgetRecord(t, r.cfg)
	if heldNow(t, r) {
		t.Error("held again at its first path")
	}
}

func TestAHoldTellsItsLoopFromAnother(t *testing.T) {
	since := time.Now().Add(-time.Hour)
	h := savedHold{Loop: "example-loop", Places: []string{"1:10", "1:11"}, Folders: []string{"1:11", "/example/state"}, Since: &since, At: since,
		Separate: []separateLoop{{ConfigPlace: "1:20", FolderPlace: "1:21"}}, Resumed: []string{"1:31"}}
	for want, places := range map[answer][][]string{
		isIt:       {{"1:10"}, {"1:9", "1:11"}, {"2:11"}, {"1:20", "1:11"}},
		isNot:      {{"1:21"}, {"2:21"}, {"1:20", "1:9"}, {"1:31"}, {"3:31"}},
		cannotTell: {{"1:9"}, {}, nil},
	} {
		for _, at := range places {
			if got := h.isLoopAt(at); got != want {
				t.Errorf("%v: %v, want %v", at, got, want)
			}
		}
	}
	dir := t.TempDir()
	config := filepath.Join(dir, "looptender.yaml")
	write(t, config, "example\n", 0o600)
	soon := time.Now().Add(time.Hour)
	recent := time.Now()
	for name, c := range map[string]struct {
		since   *time.Time
		folders []string
		copy    bool
	}{
		"made after the stop":                      {&since, h.Folders, true},
		"the clock was set back since the stop":    {&soon, h.Folders, true},
		"made at the moment of the stop":           {&recent, h.Folders, true},
		"the stopped loop's folder was not known":  {&recent, []string{"/example/state"}, true},
		"a stop that has not recorded when it was": {nil, h.Folders, true},
	} {
		at := h
		at.Since, at.Folders = c.since, c.folders
		if got := at.mayBeACopy(config, dir); got != c.copy {
			t.Errorf("%s: %t", name, got)
		}
	}
	time.Sleep(100 * time.Millisecond)
	later := time.Now()
	h.Since = &later
	if h.mayBeACopy(config, dir) {
		t.Error("a loop that was there before the stop is taken for a copy")
	}
	h.Folders = []string{"/example/state"}
	if !h.mayBeACopy(config, dir) {
		t.Error("a loop is let go although the stopped loop's folder was not known")
	}
	h.At = time.Now().Add(time.Hour)
	if h.resumedAt(time.Now()); h.ResumedAt.Before(h.At) {
		t.Errorf("resumed at %v, before the stop at %v", h.ResumedAt, h.At)
	}
}

func TestStudioAndTelegramSayHowToGoOnWhileTheFileNamesAnotherLoop(t *testing.T) {
	r := quietLoop(t)
	other := copyOfLoop(t, r, "example-other")
	stoppedOutside(t, r)
	entry, _ := clientEntry(r.reg, registeredID(t, r.reg))
	nameTheConfigurationOf(t, r, other)
	l, detail, card := shownFor(t, r.reg, entry)
	for _, text := range []string{l.Detail, detail, card} {
		if !strings.Contains(text, "names example-other now") || !strings.Contains(text, "resume -c ") || !strings.Contains(text, "That leaves example-loop held") {
			t.Errorf("%s", text)
		}
	}
	if !strings.Contains(detail, "resume -c "+commandQuote(r.cfg)) || strings.Contains(l.Detail+card, filepath.Dir(r.cfg)) {
		t.Errorf("%s %s", detail, card)
	}
}

func TestTelegramNamesTheFolderWhenSavedHoldsCannotBeRead(t *testing.T) {
	r := quietLoop(t)
	_, file, err := loadSavedHold(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(file)
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "", 0o600)
	entry, _ := clientEntry(r.reg, registeredID(t, r.reg))
	l, detail, card := shownFor(t, r.reg, entry)
	for _, text := range []string{l.Detail, card} {
		if !strings.Contains(text, "The folder saved-holds") || strings.Contains(text, filepath.Base(file)) || strings.Contains(text, filepath.Dir(dir)) {
			t.Errorf("%s", text)
		}
	}
	if !strings.Contains(detail, dir+" is a file, not a folder") {
		t.Errorf("%s", detail)
	}
}

func TestAStopAfterAnUnreadableOneTellsNoLoopApartByTime(t *testing.T) {
	r := quietLoop(t)
	early := copyOfLoop(t, r, "example-loop")
	time.Sleep(100 * time.Millisecond)
	_, file, err := loadSavedHold(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, file, "{", 0o600)
	stoppedOutside(t, r)
	if !heldNow(t, early) || !heldNow(t, r) {
		t.Error("not held although the first stop is not known")
	}
	if code, text := early.stop("resume"); code != exitOK || heldNow(t, early) || !heldNow(t, r) {
		t.Errorf("%d %s", code, text)
	}
}
