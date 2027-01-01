//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/daemoninfo"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

func folderContents(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("find", dir, "-type", "f", "-exec", "cksum", "{}", "+").CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	return string(out)
}

func setAside(t *testing.T, dir string) string {
	t.Helper()
	real, err := canonicalFuturePath(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(real, real+"-aside"); err != nil {
		t.Fatal(err)
	}
	return real + "-aside"
}

func freshLoopFolder(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "fresh")
	if _, err := control.Update(dir, func(f *control.File) { f.Enabled = true }); err != nil {
		t.Fatal(err)
	}
	return dir
}

func forgetRecord(t *testing.T, path string) {
	t.Helper()
	for _, name := range configRecordPaths(path) {
		if err := os.Remove(name); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
}

func TestACheckRunsNothingWhenTheStateFolderWasReplaced(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, r *runningTurn){
		"its folder on record": func(t *testing.T, r *runningTurn) { recordsStateFolder(t, r, r.dir) },
		"an earlier record":    func(*testing.T, *runningTurn) {},
		"no record":            func(t *testing.T, r *runningTurn) { forgetRecord(t, r.cfg) },
	} {
		for _, to := range []string{"another loop", "a fresh folder", "its own folder elsewhere"} {
			t.Run(name+" and a link to "+to, func(t *testing.T) {
				r := newRunningTurn(t, state.Primary, codexStandIn)
				r.kill(t)
				recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
				recordAsLoaded(t, r.cfg)
				prepare(t, r)
				aside := setAside(t, r.dir)
				target := aside
				switch to {
				case "another loop":
					target = newRunningTurn(t, state.Primary, codexStandIn).dir
					t.Setenv(registryDirEnv, r.reg)
				case "a fresh folder":
					target = freshLoopFolder(t)
				}
				leadTo(t, r.dir, target)
				before := folderContents(t, target)
				for range 2 {
					if code, text := r.stop("tick"); code != exitSkipped || !strings.Contains(text, stateFolderNote) {
						t.Errorf("%d %s", code, text)
					}
				}
				if after := folderContents(t, target); after != before {
					t.Errorf("the check wrote in the folder the link leads to:\n%s\n%s", before, after)
				}
				if name == "an earlier record" && loadConfigRecord(r.cfg).StateFolder != "" {
					t.Error("the record took the folder the link leads to")
				}
				if err := os.Remove(r.dir); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(aside, r.dir); err != nil {
					t.Fatal(err)
				}
				if code, text := r.stop("status"); code != exitOK || strings.Contains(text, "leads to another folder") {
					t.Errorf("after the folder was put back: %d %s", code, text)
				}
				if code, text := r.stop("tick"); code == exitSkipped {
					t.Errorf("after the folder was put back: %d %s", code, text)
				}
			})
		}
	}
}

func TestACheckHoldsTheLoopInItsOwnFolderWhenALinkToItWasChanged(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	link, fresh := filepath.Join(r.fixture.dir, "linked"), freshLoopFolder(t)
	leadTo(t, link, r.dir)
	nameStateDir(t, r.cfg, link)
	recordedBeforeAnEdit(t, r.cfg, link, configChangedNote)
	recordAsLoaded(t, r.cfg)
	recordsStateFolder(t, r, link)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	leadTo(t, link, fresh)
	before := folderContents(t, fresh)
	if code, text := r.stop("tick"); code != exitSkipped {
		t.Errorf("%d %s", code, text)
	}
	if ctl := holdsOf(t, r.dir); !ctl.AwaitingUser || ctl.Note != stateFolderNote {
		t.Errorf("%+v", ctl)
	}
	if folderContents(t, fresh) != before {
		t.Error("the check wrote in the folder the link leads to")
	}
}

func TestADaemonRunsNothingOnceTheStateFolderIsReplaced(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
	forgetRecord(t, r.cfg)
	fresh := freshLoopFolder(t)
	before := folderContents(t, fresh)
	checked := func() time.Time {
		st, err := state.Load(r.dir)
		if err != nil {
			return time.Time{}
		}
		return st.CheckedAt
	}
	earlier := checked()
	var out, errs safeBuffer
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	cfg := mustLoad(t, r.cfg)
	go func() {
		defer close(done)
		daemon(env{ctx, &out, &errs}, cfg, r.cfg, false)
	}()
	end := func() {
		cancel()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Fatal("the daemon did not end")
		}
	}
	defer end()
	within := func(what string, ok func() bool) {
		t.Helper()
		for until := time.Now().Add(30 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(until) {
				t.Fatalf("%s: %s", what, errs.String())
			}
		}
	}
	within("the daemon made no check", func() bool {
		now, err := daemoninfo.Query(ctx, r.dir)
		return err == nil && now.Phase == "waiting" && checked().After(earlier)
	})
	aside := setAside(t, r.dir)
	leadTo(t, r.dir, fresh)
	within("the daemon did not notice the other folder", func() bool { return strings.Contains(errs.String(), stateFolderNote) })
	time.Sleep(2 * time.Second)
	end()
	if after := folderContents(t, fresh); after != before {
		t.Errorf("the daemon wrote in the folder the link leads to:\n%s\n%s", before, after)
	}
	if !exists(aside) {
		t.Error("the loop's own folder is gone")
	}
}

func TestDoctorPrintsHowToGoOnAfterALinkedStateFolderIsNamedItself(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	t.Setenv(registryDirEnv, filepath.Join(t.TempDir(), "registry"))
	link := filepath.Join(r.fixture.dir, "linked")
	leadTo(t, link, r.dir)
	nameStateDir(t, r.cfg, link)
	recordedBeforeAnEdit(t, r.cfg, link, configChangedNote)
	recordAsLoaded(t, r.cfg)
	if code, text := r.stop("tick"); code != exitSkipped || !strings.Contains(text, stateFolderNote) {
		t.Errorf("%d %s", code, text)
	}
	own, err := canonicalFuturePath(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	nameStateDir(t, r.cfg, own)
	if _, text := r.stop("doctor"); !strings.Contains(text, " config move -c ") {
		t.Error(text)
	}
	to := filepath.Join(t.TempDir(), "moved")
	if code, text := r.stop("config", "move", "--to", to); code != exitOK {
		t.Fatalf("%d %s", code, text)
	}
	r.cfg = filepath.Join(to, filepath.Base(r.cfg))
	if code, text := r.stop("tick"); code != exitOK {
		t.Errorf("%d %s", code, text)
	}
	if code, text := r.stop("stop"); code != exitOK || !holdsOf(t, own).Stop {
		t.Errorf("%d %s", code, text)
	}
}

func TestAStartRefusesAReplacedStateFolder(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
	recordAsLoaded(t, r.cfg)
	recordsStateFolder(t, r, r.dir)
	setAside(t, r.dir)
	fresh := freshLoopFolder(t)
	leadTo(t, r.dir, fresh)
	before := folderContents(t, fresh)
	var out, errs bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if code := daemon(env{ctx, &out, &errs}, mustLoad(t, r.cfg), r.cfg, false); code != exitFailed || !strings.Contains(errs.String(), "daemon refused, nothing changed: the path of the loop's state folder") {
		t.Errorf("%d %s", code, errs.String())
	}
	errs.Reset()
	if code := startResolved(env{ctx, &out, &errs}, r.cfg, true, false, nil); code != exitFailed || !strings.Contains(errs.String(), "refused, nothing changed: the path of the loop's state folder") {
		t.Errorf("%d %s", code, errs.String())
	}
	if folderContents(t, fresh) != before {
		t.Error("a refused start wrote in the folder the link leads to")
	}
}

func TestAHoldWithoutARecordIsSavedOutsideAFolderReachedThroughALink(t *testing.T) {
	for _, registered := range []bool{true, false} {
		for _, args := range [][]string{{"stop"}, {"stop", "--immediately"}, {"pause"}} {
			name := strings.Join(args, " ") + " of a registered loop"
			if !registered {
				name = strings.Join(args, " ") + " of a loop that is not registered"
			}
			t.Run(name, func(t *testing.T) {
				r, other := newRunningTurn(t, state.Primary, codexStandIn), newRunningTurn(t, state.Primary, codexStandIn)
				r.kill(t)
				t.Setenv(registryDirEnv, r.reg)
				if !registered {
					entries, err := registry.Load(r.reg)
					if err != nil {
						t.Fatal(err)
					}
					if err := registry.Remove(r.reg, entries.Entries[0].ID); err != nil {
						t.Fatal(err)
					}
				}
				recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
				forgetRecord(t, r.cfg)
				setAside(t, r.dir)
				leadTo(t, r.dir, other.dir)
				want := exitOK
				if len(args) > 1 {
					want = exitFailed
				}
				if code, text := r.stop(args...); code != want || !strings.Contains(text, "is saved outside it") || !strings.Contains(text, "the path of the loop's state folder") {
					t.Errorf("%d %s", code, text)
				}
				if h, _, err := loadSavedHold(r.cfg); err != nil || h == nil || h.Stop != (args[0] == "stop") || h.Paused != (args[0] == "pause") {
					t.Errorf("%+v %v", h, err)
				}
				if ctl := holdsOf(t, other.dir); ctl.Stop || ctl.Paused {
					t.Errorf("the hold went to the other loop: %+v", ctl)
				}
				if exists(filepath.Join(string(other.turn), "stop-request.json")) {
					t.Error("the other loop's turn was asked to stop")
				}
			})
		}
	}
}

func TestALoopRegisteredThroughALinkIsHeldUntilItIsRegisteredAgain(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	real, err := canonicalFuturePath(r.fixture.dir)
	if err != nil {
		t.Fatal(err)
	}
	through := filepath.Join(t.TempDir(), "projects")
	leadTo(t, through, real)
	nameStateDir(t, r.cfg, filepath.Join(through, "state"))
	reg := filepath.Join(t.TempDir(), "registry")
	if _, err := registry.Add(reg, "example-loop", r.cfg, filepath.Join(through, "state")); err != nil {
		t.Fatal(err)
	}
	t.Setenv(registryDirEnv, reg)
	recordedBeforeAnEdit(t, r.cfg, filepath.Join(through, "state"), configChangedNote)
	forgetRecord(t, r.cfg)
	code, text := r.stop("tick")
	if code != exitSkipped || !strings.Contains(text, "goes through a link, "+through) && !strings.Contains(text, "goes through a link, /private"+through) {
		t.Fatalf("%d %s", code, text)
	}
	runPrinted(t, text)
	if code, text := r.stop("tick"); code != exitOK || holdsOf(t, r.dir).AwaitingUser {
		t.Errorf("%d %s", code, text)
	}
	if code, text := r.stop("stop"); code != exitOK || !holdsOf(t, r.dir).Stop {
		t.Errorf("%d %s", code, text)
	}
}

func TestAReplacedStateFolderIsNoticedOnce(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	if code, out, errs := f.cmd("enable", "-c", f.cfg); code != exitOK {
		t.Fatal(out, errs)
	}
	tg := pairAwayTelegram(t, f)
	if code, out, errs := f.cmd("afk", "--level", "routine", "--for", "2h", "--scope", "all"); code != exitOK {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	recordedBeforeAnEdit(t, f.cfg, f.stateDir, configChangedNote)
	recordAsLoaded(t, f.cfg)
	record := loadConfigRecord(f.cfg)
	own, err := canonicalFuturePath(f.stateDir)
	if err != nil {
		t.Fatal(err)
	}
	record.StateFolder = own
	if err := record.save(f.cfg); err != nil {
		t.Fatal(err)
	}
	setAside(t, f.stateDir)
	leadTo(t, f.stateDir, freshLoopFolder(t))
	before := len(tg.texts())
	for range 3 {
		f.cmd("tick", "-c", f.cfg)
	}
	if sent := tg.texts()[before:]; len(sent) != 1 || strings.Contains(sent[0], "example-loop") || strings.Contains(sent[0], own) {
		t.Errorf("%q", sent)
	}
}

func TestAStopIsNeverSavedInAFolderThatTakesThePlaceOfTheLoopsOwn(t *testing.T) {
	r, fresh := newRunningTurn(t, state.Primary, codexStandIn), freshLoopFolder(t)
	r.kill(t)
	recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
	own := recordsStateFolder(t, r, r.dir)
	link, aside := own+"-link", own+"-aside"
	leadTo(t, link, fresh)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for ctx.Err() == nil {
			os.Rename(own, aside)
			os.Rename(link, own)
			time.Sleep(500 * time.Microsecond)
			os.Rename(own, link)
			os.Rename(aside, own)
			time.Sleep(500 * time.Microsecond)
		}
	}()
	saved := 0
	for range 40 {
		if code, _ := r.stop("stop"); code == exitOK {
			saved++
		}
	}
	cancel()
	<-stopped
	if holdsOf(t, fresh).Stop {
		t.Error("a stop was saved in the folder that took the place of the loop's own")
	}
	if saved > 0 && !holdsOf(t, own).Stop && !keptOutside(t, r.cfg) {
		t.Error("a stop was reported as saved and is neither in the loop's own folder nor saved outside it")
	}
}

func printedCommands(t *testing.T, text string) [][]string {
	t.Helper()
	var commands [][]string
	for line := range strings.Lines(text) {
		rest, ok := strings.CutPrefix(line, "  "+initCommandPrefix()+" ")
		if !ok {
			continue
		}
		out, err := exec.Command("/bin/sh", "-c", "printf '%s\\n' "+rest).Output()
		if err != nil {
			t.Fatal(err)
		}
		args := strings.Split(strings.TrimSpace(string(out)), "\n")
		if !slices.ContainsFunc(commands, func(c []string) bool { return slices.Equal(c, args) }) {
			commands = append(commands, args)
		}
	}
	return commands
}

func linkedLoop(t *testing.T, resolved bool) *runningTurn {
	t.Helper()
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	link := filepath.Join(r.fixture.dir, "linked")
	leadTo(t, link, r.dir)
	nameStateDir(t, r.cfg, link)
	r.reg = filepath.Join(t.TempDir(), "registry")
	t.Setenv(registryDirEnv, r.reg)
	if resolved {
		if code, out, errs := registryRun(t, r.reg, "add", "-c", r.cfg); code != exitOK {
			t.Fatal(out, errs)
		}
	} else if _, err := registry.Add(r.reg, "example-loop", r.cfg, link); err != nil {
		t.Fatal(err)
	}
	recordedBeforeAnEdit(t, r.cfg, link, configChangedNote)
	recordAsLoaded(t, r.cfg)
	return r
}

func TestALinkedStateFolderAddedToTheRegistryRunsAndIsLearned(t *testing.T) {
	r := linkedLoop(t, true)
	if code, text := r.stop("tick"); code != exitOK || holdsOf(t, r.dir).AwaitingUser {
		t.Fatalf("%d %s", code, text)
	}
	own, err := canonicalFuturePath(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := loadConfigRecord(r.cfg).StateFolder; got != own {
		t.Errorf("learned %q, want %q", got, own)
	}
	if code, text := r.stop("stop"); code != exitOK || !holdsOf(t, r.dir).Stop {
		t.Errorf("%d %s", code, text)
	}
}

func TestThePrintedCommandsEndTheHoldOfALinkedStateFolder(t *testing.T) {
	for _, recorded := range []bool{true, false} {
		name := "with a record"
		if !recorded {
			name = "without a record"
		}
		t.Run(name, func(t *testing.T) {
			r := linkedLoop(t, false)
			if !recorded {
				forgetRecord(t, r.cfg)
			}
			before := folderContents(t, r.dir)
			for _, args := range [][]string{{"stop"}, {"stop", "--immediately"}, {"pause"}} {
				code, text := r.stop(args...)
				if want := map[bool]int{true: exitFailed, false: exitOK}[len(args) > 1]; code != want || !strings.Contains(text, "is saved outside it") || !strings.Contains(text, "Nothing was written there") {
					t.Errorf("%v: %d %s", args, code, text)
				}
			}
			if folderContents(t, r.dir) != before {
				t.Error("something was written")
			}
			_, text := r.stop("status")
			commands := printedCommands(t, text)
			if len(commands) != 3 {
				t.Fatalf("%q in %s", commands, text)
			}
			if strings.Contains(text, "looptender config move") != recorded {
				t.Errorf("config move is named: %v in %s", !recorded, text)
			}
			follow := func(commands [][]string) {
				for _, args := range commands {
					var out, errs bytes.Buffer
					if code := run(t.Context(), args, &out, &errs); code != exitOK {
						t.Fatalf("%q: %d %s %s", args, code, out.String(), errs.String())
					}
				}
			}
			follow(commands[:2])
			if code, text := r.stop("tick"); code != exitOK || holdsOf(t, r.dir).AwaitingUser {
				t.Errorf("%d %s", code, text)
			}
			if ctl := holdsOf(t, r.dir); !ctl.Stop || !ctl.Paused {
				t.Errorf("the saved stop and pause are not in the loop's controls: %+v", ctl)
			}
			follow(commands[2:])
			if ctl := holdsOf(t, r.dir); !ctl.Supervising() {
				t.Errorf("held after the printed resume: %+v", ctl)
			}
			if code, text := r.stop("stop"); code != exitOK || !holdsOf(t, r.dir).Stop {
				t.Errorf("%d %s", code, text)
			}
			for _, command := range []string{"doctor", "status"} {
				if _, text := r.stop(command); recorded && !strings.Contains(text, initCommandPrefix()+" config move -c "+commandQuote(r.cfg)) {
					t.Errorf("%s does not print the config move command: %s", command, text)
				}
			}
		})
	}
}

func TestAStateFolderMessageNamesEachPathOnce(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
	recordAsLoaded(t, r.cfg)
	recordsStateFolder(t, r, r.dir)
	parent, err := canonicalFuturePath(r.fixture.dir)
	if err != nil {
		t.Fatal(err)
	}
	for named, leadsTo := range map[string]string{filepath.Join(parent, "a"): filepath.Join(parent, "a"), filepath.Join(parent, "b"): stateFolderUnfollowed} {
		if where := (stateFolder{named: named, leadsTo: leadsTo}).where(); strings.Count(where, named) != 1 || strings.Contains(where, "leads to") {
			t.Error(where)
		}
	}
}

func TestASaveNeverGoesByPathWhenTheFolderIsGoneForAMoment(t *testing.T) {
	r, fresh := newRunningTurn(t, state.Primary, codexStandIn), freshLoopFolder(t)
	r.kill(t)
	own, err := canonicalFuturePath(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	aside := setAside(t, own)
	go func() {
		time.Sleep(10 * time.Millisecond)
		os.Symlink(fresh, own)
	}()
	if _, err := saveHoldIn(own, 1<<20, nil, func(f *control.File) error { f.Stop = true; return nil }); err == nil {
		t.Error("the stop was reported as saved")
	}
	if holdsOf(t, fresh).Stop || holdsOf(t, aside).Stop {
		t.Error("the stop was saved in another folder")
	}
}

func TestStudioRegistersTheFolderAStateDirLeadsTo(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	link := filepath.Join(r.fixture.dir, "linked")
	leadTo(t, link, r.dir)
	nameStateDir(t, r.cfg, link)
	reg := filepath.Join(t.TempDir(), "registry")
	if err := studioCoordinatorRegister(&panelChanges{registry: reg}, mustLoad(t, r.cfg), r.cfg); err != nil {
		t.Fatal(err)
	}
	own, err := canonicalFuturePath(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := registry.Load(reg)
	if err != nil || len(entries.Entries) != 1 || entries.Entries[0].StateDir != own {
		t.Errorf("%+v %v, want %s", entries, err, own)
	}
}

func TestTheFolderOnRecordIsKnownByItsRealPathToo(t *testing.T) {
	r, fresh := newRunningTurn(t, state.Primary, codexStandIn), freshLoopFolder(t)
	r.kill(t)
	recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
	own := recordsStateFolder(t, r, r.dir)
	setAside(t, own)
	leadTo(t, own, fresh)
	real, err := canonicalFuturePath(fresh)
	if err != nil {
		t.Fatal(err)
	}
	if f := loadConfigRecord(r.cfg).folder(r.cfg, own); f.own == real || !f.replaced() {
		t.Errorf("%+v", f)
	}
	if inItsOwnParent(own, real) {
		t.Error("a folder that is not a link was taken for another one")
	}
}
