//go:build darwin || linux

package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/telegram"
)

func eachRecordedState(t *testing.T, check func(t *testing.T, f *fixture, dir, reg, key string)) {
	for name, edit := range map[string]func(t *testing.T, f *fixture, other string){
		"does not parse":         func(t *testing.T, f *fixture, _ string) { editAsTheAgent(t, f.cfg, "loop:\n", "loop: [\n") },
		"fallbacks do not parse": func(t *testing.T, f *fixture, _ string) { write(t, filepath.Join(f.dir, "fallbacks.yaml"), "[", 0o600) },
		"deleted": func(t *testing.T, f *fixture, _ string) {
			if err := os.Remove(f.cfg); err != nil {
				t.Fatal(err)
			}
		},
		"another state folder": func(t *testing.T, f *fixture, other string) {
			raw, err := os.ReadFile(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(string(raw), "\n")
			i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "  state_dir:") })
			lines[i] = "  state_dir: " + other
			write(t, f.cfg, strings.Join(lines, "\n"), 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := laneFixture(t)
			dir, other := filepath.Join(f.dir, "state"), filepath.Join(t.TempDir(), "other")
			reg, key := laneRegistry(t, f)
			recordedBeforeAnEdit(t, f.cfg, dir, configChangedNote)
			edit(t, f, other)
			check(t, f, dir, reg, key)
			if exists(other) {
				t.Error("the folder the changed file names was written")
			}
			if calls := stopCalls(f); len(calls) != 0 {
				t.Errorf("BB was asked to stop %q", calls)
			}
		})
	}
}

func holdsOf(t *testing.T, dir string) control.File {
	t.Helper()
	ctl, err := control.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return ctl
}

func TestStopAndPauseAreSavedInTheRecordedStateFolder(t *testing.T) {
	for _, args := range [][]string{{"pause"}, {"stop"}, {"stop", "--lanes"}, {"stop", "--immediately"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			eachRecordedState(t, func(t *testing.T, f *fixture, dir, _, _ string) {
				code, out, errs := f.run(args...)
				ctl := holdsOf(t, dir)
				if args[0] == "stop" && !ctl.Stop || args[0] == "pause" && !ctl.Paused || slices.Contains(args, "--lanes") != (ctl.StopLanesAt != nil) {
					t.Errorf("not saved: %+v", ctl)
				}
				want := exitOK
				if slices.Contains(args, "--immediately") {
					want = exitFailed
				}
				if code != want {
					t.Errorf("exit %d", code)
				}
				if !strings.Contains(errs, "state folder on record is used: "+dir) || args[0] == "stop" && !strings.Contains(out, stopChangedEndIt) {
					t.Errorf("%s\n%s", out, errs)
				}
			})
		})
	}
}

func TestStatusReadsTheRecordedStateFolder(t *testing.T) {
	eachRecordedState(t, func(t *testing.T, f *fixture, dir, _, _ string) {
		if code, _, errs := f.run("pause"); code != exitOK {
			t.Fatal(errs)
		}
		for _, args := range [][]string{{"status"}, {"status", "--json"}} {
			code, out, errs := f.run(args...)
			unloaded := strings.Contains(errs, "cannot be loaded")
			if code != exitOK || !strings.Contains(out, "paused") || !strings.Contains(errs, dir) || unloaded != (strings.Contains(out, "configNotLoaded") || strings.Contains(out, "not shown: the routes")) {
				t.Errorf("%v: %d %s %s", args, code, out, errs)
			}
		}
	})
}

func TestRegisteredStopAndPauseAreSavedInTheRecordedStateFolder(t *testing.T) {
	eachRecordedState(t, func(t *testing.T, f *fixture, dir, reg, key string) {
		reader := &dockReader{directory: reg, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon, ctx: context.Background()}
		loops := reader.read(context.Background(), false).Loops
		if len(loops) != 1 || !slices.Equal(loops[0].Can, []string{"pause", "stop"}) || loops[0].Evidence != "partial" {
			t.Fatalf("%+v", loops)
		}
		c, err := newPanelChanges(context.Background(), reg, reader, time.Now(), time.Now)
		if err != nil {
			t.Fatal(err)
		}
		c.caller = ""
		for _, k := range []string{key, panelGroupKey} {
			for _, action := range []string{"pause", "stop"} {
				if _, err := control.Update(dir, func(ctl *control.File) { ctl.Paused, ctl.Stop = false, false }); err != nil {
					t.Fatal(err)
				}
				prep := c.prepareAs("example-session", k, action, true)
				if prep.Preview == nil {
					t.Fatalf("%s %s: %+v", k, action, prep.Result)
				}
				done := c.confirm("example-session", k, action, prep.Preview.Form, holdOptions{})
				ctl := holdsOf(t, dir)
				if action == "pause" && !ctl.Paused || action == "stop" && !ctl.Stop || done.Result == nil || done.Result.Outcome != map[string]string{"pause": "done", "stop": "partial"}[action] {
					t.Errorf("%s %s: %+v %+v", k, action, done.Result, ctl)
				}
			}
		}
	})
}

func TestHoldsSayWhereTheyGoWhenTheRecordCannotBeRead(t *testing.T) {
	for _, command := range []string{"stop", "pause"} {
		t.Run(command, func(t *testing.T) {
			f := laneFixture(t)
			dir := filepath.Join(f.dir, "state")
			recordedBeforeAnEdit(t, f.cfg, dir, configUnreadableNote)
			code, _, errs := f.run(command)
			ctl := holdsOf(t, dir)
			if code != exitOK || !ctl.Stop && !ctl.Paused || !strings.Contains(errs, "goes to the one the configuration names now, and nowhere else: "+dir) {
				t.Errorf("%d %s %+v", code, errs, ctl)
			}
			editAsTheAgent(t, f.cfg, "loop:\n", "loop: [\n")
			if code, _, errs := f.run(command); code != exitUsage || !strings.Contains(errs, "Nothing was saved") {
				t.Errorf("%d %s", code, errs)
			}
		})
	}
}

func TestAStopFromTelegramSaysWhenTheTurnGoesOn(t *testing.T) {
	_, text := formatTelegramHoldOutcome(telegram.ActionStop, clientHoldReport{ControlSave: "confirmed", LeftBecause: configChangedReason}, exitOK)
	if !strings.Contains(text, "does not end a running turn") || strings.Contains(text, "left to the loop's checks") {
		t.Error(text)
	}
}
