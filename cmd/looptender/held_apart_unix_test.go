//go:build darwin || linux

package main

import (
	"errors"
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

func resumed(t *testing.T, r *runningTurn) {
	t.Helper()
	if code, text := r.stop("resume"); code != exitOK || heldNow(t, r) {
		t.Fatalf("held after its resume: %d %s", code, text)
	}
}

func TestAStopLeavesARegisteredLoopOfTheSameNameAlone(t *testing.T) {
	r := quietLoop(t)
	other, unregistered := copyOfLoop(t, r, "example-loop"), copyOfLoop(t, r, "example-loop")
	registerLoop(t, r, other)
	stoppedOutside(t, r)
	if heldNow(t, other) || !heldNow(t, r) || !heldNow(t, unregistered) {
		t.Errorf("registered %v, stopped %v, not registered %v", heldNow(t, other), heldNow(t, r), heldNow(t, unregistered))
	}
	resumed(t, unregistered)
	stoppedOutside(t, r)
	if heldNow(t, other) || !heldNow(t, unregistered) {
		t.Error("a second stop does not have its own list")
	}
	resumed(t, unregistered)
	registerLoop(t, r, unregistered)
	stoppedOutside(t, r)
	if heldNow(t, other) || heldNow(t, unregistered) || !heldNow(t, r) {
		t.Error("a loop registered before the stop is held")
	}
}

func TestALoopLeftAloneIsHeldOnceItsPlaceChanges(t *testing.T) {
	for how, change := range map[string]func(t *testing.T, r *runningTurn) *runningTurn{
		"moved": func(t *testing.T, r *runningTurn) *runningTurn { return movedLoop(t, r, "example-loop") },
		"folder replaced": func(t *testing.T, r *runningTurn) *runningTurn {
			aside := setAside(t, r.dir)
			copyFolder(t, aside, r.dir)
			return r
		},
	} {
		t.Run(how, func(t *testing.T) {
			r := quietLoop(t)
			other := copyOfLoop(t, r, "example-loop")
			registerLoop(t, r, other)
			stoppedOutside(t, r)
			if heldNow(t, other) {
				t.Fatal("held before the change")
			}
			if other = change(t, other); !heldNow(t, other) {
				t.Error("not held after the change")
			}
			resumed(t, other)
		})
	}
}

func TestEachStopKeepsItsOwnRecord(t *testing.T) {
	r := quietLoop(t)
	stoppedOutside(t, r)
	copied := copyOfLoop(t, r, "example-loop")
	registerLoop(t, r, copied)
	_, first, err := loadSavedHold(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	resumed(t, r)
	stoppedOutside(t, r)
	if after, err := os.ReadFile(first); err != nil || string(after) != string(before) {
		t.Errorf("the first record changed: %v", err)
	}
	if !heldNow(t, copied) || !heldNow(t, r) {
		t.Error("a copy the first stop held runs after the second")
	}
	resumed(t, copied)
	if !heldNow(t, r) {
		t.Error("the resume of the copy ended the stop of the first loop")
	}
	resumed(t, r)
}

func TestAStopAfterAnUnreadableOneLeavesNoLoopOut(t *testing.T) {
	r := quietLoop(t)
	other := copyOfLoop(t, r, "example-loop")
	registerLoop(t, r, other)
	stoppedOutside(t, r)
	_, file, err := loadSavedHold(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, file, "{", 0o600)
	stoppedOutside(t, r)
	if !heldNow(t, other) || !heldNow(t, r) {
		t.Error("not held although the first stop is not known")
	}
	resumed(t, other)
	if !heldNow(t, r) {
		t.Error("the stopped loop runs")
	}
}

func TestAPlaceOfTheStoppedLoopIsNeverLeftOut(t *testing.T) {
	r := quietLoop(t)
	stoppedOutside(t, r)
	resumed(t, r)
	away := setAside(t, r.dir)
	moved := movedLoop(t, r, "example-loop")
	if err := os.Rename(filepath.Join(filepath.Dir(moved.cfg), filepath.Base(away)), moved.dir); err != nil {
		t.Fatal(err)
	}
	registerLoop(t, r, moved)
	if err := os.MkdirAll(filepath.Dir(r.cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, r.cfg, "loop: [", 0o600)
	if code, text := r.stop("stop"); code != exitOK {
		t.Fatalf("%d %s", code, text)
	}
	if !heldNow(t, moved) {
		t.Error("the loop that was at this path is left out")
	}
}

func TestAStopOfANewProjectAtAnOldPathLeavesTheFirstLoopAlone(t *testing.T) {
	r := quietLoop(t)
	stoppedOutside(t, r)
	moved := movedLoop(t, r, "example-loop")
	resumed(t, moved)
	registerLoop(t, r, moved)
	project := copyOfLoop(t, moved, "example-loop")
	if err := os.MkdirAll(filepath.Dir(r.cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, at := range []string{project.dir, project.cfg} {
		if err := os.Rename(at, filepath.Join(filepath.Dir(r.cfg), filepath.Base(at))); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(moved.cfg), "fallbacks.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(filepath.Dir(r.cfg), "fallbacks.yaml"), string(raw), 0o600)
	nameStateDir(t, r.cfg, r.dir)
	forgetRecord(t, r.cfg)
	resumed(t, r)
	stoppedOutside(t, r)
	if !heldNow(t, r) || heldNow(t, moved) {
		t.Errorf("the new project is held: %v, the first loop: %v", heldNow(t, r), heldNow(t, moved))
	}
}

func TestAnExemptionNeedsTheWholeIdentity(t *testing.T) {
	const config, folder, file = "/example/b/looptender.yaml", "/example/b/state", "7:21:100.5"
	h := savedHold{Exempt: []exemptLoop{{config, folder, file}}, heldLoop: heldLoop{Loop: "example-loop",
		heldPlaces: heldPlaces{Configs: []string{"/example/a/looptender.yaml"}, Folders: []string{"/example/a/state"}, Files: []string{"7:10:90.1", "7:11:90.2"}}}}
	here := func(change func(l *loopHere)) loopHere {
		l := loopHere{loop: "example-loop", config: config, folder: folder, configFile: "7:20:100.4", folderFile: file}
		change(&l)
		return l
	}
	if h.reaches(here(func(*loopHere) {})) {
		t.Error("the loop that was left out is held")
	}
	for name, change := range map[string]func(l *loopHere){
		"another disk":          func(l *loopHere) { l.folderFile = "8:21:100.5" },
		"another number":        func(l *loopHere) { l.folderFile = "7:22:100.5" },
		"made at another time":  func(l *loopHere) { l.folderFile = "7:21:100.6" },
		"no creation time":      func(l *loopHere) { l.folderFile = "7:21:" },
		"nothing can be read":   func(l *loopHere) { l.folderFile = "" },
		"another configuration": func(l *loopHere) { l.config = "/example/c/looptender.yaml" },
		"another folder":        func(l *loopHere) { l.folder = "/example/c/state" },
		"folder not known":      func(l *loopHere) { l.folder, l.folderFile = "", "" },
		"the stopped file":      func(l *loopHere) { l.configFile = "7:10:90.1" },
		"the stopped folder, renamed loop": func(l *loopHere) {
			l.loop, l.folderFile = "example-other", "7:11:90.2"
		},
		"the stopped path, renamed loop": func(l *loopHere) {
			l.loop, l.config = "example-other", "/example/a/looptender.yaml"
		},
	} {
		if !h.reaches(here(change)) {
			t.Errorf("%s: not held", name)
		}
	}
	if h.reaches(here(func(l *loopHere) { l.loop, l.folderFile = "example-other", "7:22:100.5" })) {
		t.Error("a loop of another name is held")
	}
}

func TestStudioTelegramAndStatusNameTheStopThatHoldsALoop(t *testing.T) {
	r := quietLoop(t)
	stoppedOutside(t, r)
	h, _, err := loadSavedHold(r.cfg)
	if err != nil {
		t.Fatal(err)
	}
	copied := copyOfLoop(t, r, "example-loop")
	entry := registerLoop(t, r, copied)
	for _, when := range []string{"before its check", "after its check"} {
		l, detail, card := shownFor(t, r.reg, entry)
		if l.State != "stopped" {
			t.Errorf("%s: %+v", when, l)
		}
		item := readTelegramStatusItem(t.Context(), telegramPollConfig{RegistryDir: r.reg, DaemonQuery: inspectDaemon}, entry, time.Now())
		if want := map[string]string{"before its check": telegram.NoResumeNextCheck}[when]; item.NoResume != want || item.CanResume != (want == "") {
			t.Errorf("%s: %+v", when, item)
		}
		_, status := copied.stop("status")
		for _, text := range []string{l.Detail, detail, card, status} {
			for _, want := range []string{"saved for example-loop", h.when(), "this loop has the same name"} {
				if !strings.Contains(text, want) {
					t.Errorf("%s: %q is not in %s", when, want, text)
				}
			}
		}
		if !strings.Contains(l.Detail, "One resume here ends that") || !strings.Contains(card, "One resume here ends that") || !strings.Contains(status, "resume -c "+commandQuote(copied.cfg)) {
			t.Errorf("%s: %s %s %s", when, l.Detail, card, status)
		}
		if !strings.Contains(detail, r.cfg) || strings.Contains(l.Detail+card, filepath.Dir(r.cfg)) {
			t.Errorf("%s: %s %s", when, detail, card)
		}
		if !heldNow(t, copied) {
			t.Fatal("not held")
		}
	}
	if code, text := copied.stop("resume"); code != exitOK || !strings.Contains(text, "The stop saved for another loop named example-loop on "+h.when()+" no longer holds this one") {
		t.Errorf("%d %s", code, text)
	}
	r.stop("tick")
	if code, text := r.stop("resume"); code != exitOK || !strings.Contains(text, "This resume ends the stop saved for example-loop on "+h.when()) {
		t.Errorf("%d %s", code, text)
	}
}

func TestAResumeThatCannotBeWrittenDownLeavesTheLoopHeld(t *testing.T) {
	r := quietLoop(t)
	stoppedOutside(t, r)
	r.stop("tick")
	at := filepath.Join(r.dir, holdNotesName)
	if err := errors.Join(os.Mkdir(at, 0o700), os.Mkdir(filepath.Join(at, "example"), 0o700)); err != nil {
		t.Fatal(err)
	}
	if code, text := r.stop("resume"); code == exitOK || !strings.Contains(text, at+" is a folder, not a file") || !strings.Contains(text, "mv ") || !holdsOf(t, r.dir).Stop {
		t.Errorf("%d %s", code, text)
	}
	if err := os.RemoveAll(at); err != nil {
		t.Fatal(err)
	}
	resumed(t, r)
}

func TestANewSetupIsNotHeldByEarlierStopsOfThatName(t *testing.T) {
	r := quietLoop(t)
	stoppedOutside(t, r)
	made := func(name string) string {
		dir, project := filepath.Join(t.TempDir(), "loop"), t.TempDir()
		initTestGitRepo(t, project)
		code, out, errs := runArgs("init", "--non-interactive", "--name", name, "--agent", "codex", "--project", project, "--task", "Example.", "--directory", dir)
		if code != exitOK {
			t.Fatalf("%d %s%s", code, out, errs)
		}
		return filepath.Join(dir, "looptender.yaml")
	}
	path := made("example-loop")
	if found, err := holdsFor(path, mustLoad(t, path)); err != nil || len(found) != 0 {
		t.Errorf("%+v %v", found, err)
	}
	if !heldNow(t, r) {
		t.Error("the stopped loop runs")
	}
	stoppedOutside(t, r)
	if found, err := holdsFor(path, mustLoad(t, path)); err != nil || len(found) != 0 {
		t.Errorf("a later stop holds a loop that was registered: %+v %v", found, err)
	}
	entry, ok := registeredEntry(path)
	if !ok {
		t.Fatal("not registered")
	}
	if code, out, errs := runArgs("registry", "remove", "--id", entry.ID); code != exitOK {
		t.Fatal(out, errs)
	}
	stoppedOutside(t, r)
	if found, err := holdsFor(path, mustLoad(t, path)); err != nil || len(found) != 1 {
		t.Errorf("a later stop does not hold a loop that is not registered: %+v %v", found, err)
	}
	if other := made("example-other"); exists(filepath.Join(filepath.Dir(other), "state")) {
		t.Error("a state folder was made without need")
	}
	h := savedHold{Stop: true, heldLoop: heldLoopAt(path, mustLoad(t, path))}
	if _, _, err := saveHoldForLater(path, h); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(filepath.Dir(path), "state")); err != nil {
		t.Fatal(err)
	}
	if err := startAfterSavedHolds(path); err != nil || exists(filepath.Join(filepath.Dir(path), "state")) {
		t.Errorf("a place of a stopped loop starts free: %v", err)
	}
}

func TestAStopForTheLoopAFileNamedSaysWhatHappensToItsRegisteredLoop(t *testing.T) {
	r := quietLoop(t)
	other := copyOfLoop(t, r, "example-other")
	_, back := nameTheConfigurationOf(t, r, other)
	open := shutControls(t, other.dir, "locked by another process")
	code, text := r.stop("stop")
	open()
	if code != exitOK || !strings.Contains(text, "The loop registered for that file, example-loop, starts nothing from the file while it names example-other") {
		t.Fatalf("%d %s", code, text)
	}
	if !heldNow(t, other) {
		t.Error("the stopped loop is not held")
	}
	back()
	if code, text := r.stop("tick"); code == exitOK || !strings.Contains(text, "a stop is saved for example-other") || holdsOf(t, r.dir).Stop {
		t.Errorf("%d %s", code, text)
	}
	entry, _ := clientEntry(r.reg, registeredID(t, r.reg))
	item := readTelegramStatusItem(t.Context(), telegramPollConfig{RegistryDir: r.reg, DaemonQuery: inspectDaemon}, entry, time.Now())
	if !item.CanResume || item.NoResume != "" {
		t.Fatalf("Telegram offers no resume: %+v", item)
	}
	ticket := ""
	for _, step := range []string{"prepare-resume", "resume"} {
		expect := map[string]string{"prepare-resume": controlExpectPrefixTag + item.ExpectPrefix}[step]
		report, code := clientResume(t.Context(), r.reg, entry.ID, step, ticket, false, "", "telegram", expect, time.Now, nil, false)
		if code != exitOK {
			t.Fatalf("%s: %d %+v", step, code, report)
		}
		ticket = report.Ticket
	}
	if heldNow(t, r) {
		t.Error("held after one resume from Telegram")
	}
	if !heldNow(t, other) {
		t.Error("the resume of the registered loop ended the stop of the other one")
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
