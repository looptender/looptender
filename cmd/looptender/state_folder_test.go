//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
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
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var out, errs bytes.Buffer
	done := make(chan int, 1)
	cfg := mustLoad(t, r.cfg)
	go func() { done <- daemon(env{ctx, &out, &errs}, cfg, r.cfg, false) }()
	time.Sleep(2 * time.Second)
	aside, fresh := setAside(t, r.dir), freshLoopFolder(t)
	leadTo(t, r.dir, fresh)
	before := folderContents(t, fresh)
	time.Sleep(4 * time.Second)
	cancel()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the daemon did not end")
	}
	if !strings.Contains(errs.String(), stateFolderNote) {
		t.Errorf("%s", errs.String())
	}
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

func TestAHoldWithoutARecordIsNotSavedThroughALink(t *testing.T) {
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
				if code, text := r.stop(args...); code != exitFailed || !strings.Contains(text, "was not saved: the path of the loop's state folder") {
					t.Errorf("%d %s", code, text)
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

func TestALoopRegisteredThroughAnotherSpellingOfItsFolderIsNotHeld(t *testing.T) {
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
	if _, replaced := replacedStateFolder(mustLoad(t, r.cfg), nil); replaced {
		t.Error("a folder reached through a linked parent counts as replaced")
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
	if saved > 0 && !holdsOf(t, own).Stop {
		t.Error("a stop was reported as saved and is not in the loop's own folder")
	}
}
