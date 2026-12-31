//go:build darwin || linux

package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
)

func copyFolder(t *testing.T, from, to string) {
	t.Helper()
	if out, err := exec.Command("cp", "-Rp", from, to).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

func filesIn(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			name, _ := filepath.Rel(dir, path)
			names = append(names, name)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return names
}

func placePipe(t *testing.T, at string) {
	t.Helper()
	if err := os.Remove(at); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(at, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestNoPipeInTheStateFolderKeepsACommandWaiting(t *testing.T) {
	ownWritableHome(t)
	f := newFixture(t)
	reg, key := laneRegistry(t, f)
	dir := filepath.Join(f.dir, "state")
	f.run("enable")
	f.tick()
	f.tick()
	names := filesIn(t, dir)
	for _, name := range []string{"incidents.json", "runs.jsonl", "sends.json", "lanes.key", "health.json", "goal.json", "launch-job.json", "replies.json", "inbox.jsonl", "loop-messages.json", "progress-holds.json", "model-switch.json", "host-episode.json", "bb-cursor.json.tmp", "wake-hint.json", "native-lanes/lanes.json"} {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if len(names) < 30 {
		t.Fatalf("the loop left only %q", names)
	}
	kept := filepath.Join(t.TempDir(), "kept")
	copyFolder(t, dir, kept)
	saved, err := savedHoldFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	r := &runningTurn{fixture: f, dir: dir, reg: reg, key: key}
	for _, name := range names {
		for _, command := range []string{"stop", "pause", "tick", "status", "every loop"} {
			if name == control.FileName && command == "every loop" {
				continue
			}
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(filepath.Dir(saved)); err != nil {
				t.Fatal(err)
			}
			copyFolder(t, kept, dir)
			placePipe(t, filepath.Join(dir, name))
			var text string
			if command == "every loop" {
				done := make(chan panelGroupResult, 1)
				go func() { done <- r.stopEveryLoop(t, false) }()
				select {
				case g := <-done:
					text = g.Text
				case <-time.After(8 * time.Second):
					t.Fatalf("%s: stopping every loop did not answer", name)
				}
			} else {
				_, text = answersInTime(t, f, command)
			}
			if command == "tick" || command == "status" {
				continue
			}
			if name == control.FileName {
				if !keptOutside(t, f.cfg) {
					t.Errorf("%s: %s was not saved outside the controls: %s", name, command, text)
				}
				continue
			}
			if ctl := holdsOf(t, dir); !ctl.Stop && !ctl.Paused {
				t.Errorf("%s: %s was not saved: %s", name, command, text)
			}
		}
	}
}

func TestAnImmediateStopEndsTheTurnWhenOneOfItsFilesIsAPipe(t *testing.T) {
	for _, name := range []string{"runs.jsonl", "incident.lock", "tick.lock", "control.lock", "targets/primary/run.json", "targets/primary/exit", "targets/primary/turn.lock"} {
		for _, command := range []string{"stop --immediately", "client stop --immediately"} {
			t.Run(name+" "+command, func(t *testing.T) {
				r := newRunningTurn(t, state.Primary, codexStandIn)
				r.kill(t)
				st, err := r.turn.Status()
				if err != nil {
					t.Fatal(err)
				}
				at := filepath.Join(r.dir, name)
				aside := at + ".aside"
				if err := os.Rename(at, aside); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
				placePipe(t, at)
				args := strings.Fields(command)
				if args[0] == "client" {
					args = append(args, "--id", registeredID(t, r.reg), "--directory", r.reg, "--json")
				}
				_, text := answersInTime(t, r.fixture, args...)
				waitUntil(t, "the turn to end", func() bool { return syscall.Kill(-st.Record.PID, 0) == syscall.ESRCH })
				if !holdsOf(t, r.dir).Stop {
					t.Errorf("not saved: %s", text)
				}
				if err := os.Remove(at); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(aside, at); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestAHoldNamesALockFileThatCannotBeMovedAsideAndWorksOnceItIsRemoved(t *testing.T) {
	ownWritableHome(t)
	f := newFixture(t)
	reg, _ := laneRegistry(t, f)
	dir := filepath.Join(f.dir, "state")
	f.run("enable")
	at := filepath.Join(dir, "control.lock")
	for _, command := range []string{"stop", "pause"} {
		restore := lock.FailControlAsideForTest(errors.New("refused for this test"))
		placePipe(t, at)
		code, text := answersInTime(t, f, command)
		if code != exitOK || !keptOutside(t, f.cfg) || !strings.Contains(text, "the loop's controls in ") || strings.Contains(text, "was not saved") || !strings.Contains(text, "control.lock cannot be moved aside") || !strings.Contains(text, "Remove what is there") {
			t.Errorf("%d %s", code, text)
		}
		if ctl := holdsOf(t, dir); ctl.Stop || ctl.Paused {
			t.Errorf("%+v", ctl)
		}
		if code, text := answersInTime(t, f, "client", command, "--id", registeredID(t, reg), "--directory", reg); code != exitOK || !strings.Contains(text, "control save confirmed") {
			t.Errorf("%d %s", code, text)
		}
		restore()
		if err := os.Remove(at); err != nil {
			t.Fatal(err)
		}
		if code, text := answersInTime(t, f, command); code != exitOK {
			t.Errorf("%d %s", code, text)
		}
		f.run("resume")
	}
}

func TestAStopIsReportedAsSavedWhenTheHistoryCannotBeWritten(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(f.dir, "state")
	f.run("enable")
	placePipe(t, filepath.Join(dir, "runs.jsonl"))
	for _, command := range []string{"stop", "pause"} {
		code, text := answersInTime(t, f, command)
		if code != exitFailed || !strings.Contains(text, "the "+command+" is saved, but could not be written to the loop's history") || !strings.Contains(text, "runs.jsonl") {
			t.Errorf("%d %s", code, text)
		}
	}
	if ctl := holdsOf(t, dir); !ctl.Stop || !ctl.Paused {
		t.Errorf("%+v", ctl)
	}
}

func TestStoppingEveryLoopGoesOnPastALoopThatDoesNotAnswer(t *testing.T) {
	r := newRunningTurn(t, state.Primary, codexStandIn)
	r.kill(t)
	save, limit := panelGroupSave, panelGroupStepWait
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold); panelGroupSave, panelGroupStepWait = save, limit })
	panelGroupStepWait = 300 * time.Millisecond
	var saves atomic.Int32
	panelGroupSave = func(ctx context.Context, registryDir, id, action, origin, caller, expect string, opts holdOptions) clientHoldReport {
		if saves.Add(1) == 1 {
			<-hold
			return clientHoldReport{}
		}
		return save(ctx, registryDir, id, action, origin, caller, expect, opts)
	}
	key := dockKey(registeredID(t, r.reg))
	began := time.Now()
	g := panelGroupApply(t.Context(), r.reg, "stop", "studio", "", []panelGroupTarget{{Key: key}, {Key: key}}, map[string]string{}, false)
	if time.Since(began) > 5*time.Second || len(g.Loops) != 2 || g.Loops[0].Outcome != "uncertain" || g.Loops[1].Outcome != "done" || !holdsOf(t, r.dir).Stop {
		t.Errorf("%+v after %s", g, time.Since(began))
	}
}

func TestARecordFarOverTheLimitIsNotRead(t *testing.T) {
	for _, name := range []string{"sends.json", "health.json", "lanes.key", "targets/primary/run.json"} {
		t.Run(name, func(t *testing.T) {
			r := newRunningTurn(t, state.Primary, codexStandIn)
			r.kill(t)
			at := filepath.Join(r.dir, name)
			kept, err := os.ReadFile(at)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(at, 64<<30); err != nil {
				t.Skip(err)
			}
			for _, command := range []string{"tick", "status", "stop"} {
				answersInTime(t, r.fixture, command)
			}
			if !holdsOf(t, r.dir).Stop {
				t.Error("the stop was not saved")
			}
			if err := os.WriteFile(at, kept, 0o600); err != nil {
				t.Fatal(err)
			}
			if r.phase(t) != runner.Running {
				t.Error("the turn did not go on")
			}
		})
	}
}
