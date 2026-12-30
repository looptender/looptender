//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/telegram"
)

func eachRecordedState(t *testing.T, check func(t *testing.T, f *fixture, dir, reg, key string)) {
	for name, edit := range map[string]func(t *testing.T, f *fixture){
		"does not parse":         func(t *testing.T, f *fixture) { editAsTheAgent(t, f.cfg, "loop:\n", "loop: [\n") },
		"fallbacks do not parse": func(t *testing.T, f *fixture) { write(t, filepath.Join(f.dir, "fallbacks.yaml"), "[", 0o600) },
		"deleted": func(t *testing.T, f *fixture) {
			if err := os.Remove(f.cfg); err != nil {
				t.Fatal(err)
			}
		},
		"another state folder": func(*testing.T, *fixture) {},
	} {
		t.Run(name, func(t *testing.T) {
			f := laneFixture(t)
			dir, other := filepath.Join(f.dir, "state"), filepath.Join(t.TempDir(), "other")
			reg, key := laneRegistry(t, f)
			recordedBeforeAnEdit(t, f.cfg, dir, configChangedNote)
			nameStateDir(t, f.cfg, other)
			edit(t, f)
			before := folderNames(t, f.dir)
			check(t, f, dir, reg, key)
			if exists(other) {
				t.Error("the folder the changed file names was written")
			}
			if after := folderNames(t, f.dir); !slices.Equal(before, after) {
				t.Errorf("the loop's folder held %q, now %q", before, after)
			}
			if calls := stopCalls(f); len(calls) != 0 {
				t.Errorf("BB was asked to stop %q", calls)
			}
		})
	}
}

func nameStateDir(t *testing.T, path, dir string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(raw), "\n")
	i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "  state_dir:") })
	lines[i] = "  state_dir: " + dir
	write(t, path, strings.Join(lines, "\n"), 0o600)
}

func folderNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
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
				if code != exitOK {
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
			if code, _, errs := f.run(command); code != exitOK || !strings.Contains(errs, "is not known. ") || !strings.Contains(errs, "the loop registry names for it is used: ") || !strings.Contains(errs, dir) {
				t.Errorf("%d %s", code, errs)
			}
			t.Setenv(registryDirEnv, filepath.Join(t.TempDir(), "registry"))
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

func TestTheStatusCardIsSentForAnUnloadedConfiguration(t *testing.T) {
	eachRecordedState(t, func(t *testing.T, f *fixture, dir, reg, key string) {
		card, _ := realPickerFixture(t)
		card.cfg.RegistryDir = reg
		card.say(t, 30, "/status")
		if len(card.sent) != 1 {
			t.Fatalf("%d cards", len(card.sent))
		}
		if got := layoutLabels(card.sent[0].ReplyMarkup); got != "[Pause] [Stop] [Refresh]" {
			t.Errorf("%s\n%s", got, card.sent[0].Text)
		}
	})
}

func TestAnUnloadedConfigurationOffersPauseAndStopAndNoResume(t *testing.T) {
	eachRecordedState(t, func(t *testing.T, f *fixture, dir, reg, key string) {
		if _, err := control.Update(dir, func(ctl *control.File) { ctl.AwaitingUser, ctl.BBTarget = true, "thr_moved" }); err != nil {
			t.Fatal(err)
		}
		reader := &dockReader{directory: reg, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon, ctx: context.Background()}
		loops := reader.read(context.Background(), false).Loops
		if len(loops) != 1 || !slices.Equal(loops[0].Can, []string{"pause", "stop"}) {
			t.Errorf("%+v", loops)
		}
		entries, err := registry.Load(reg)
		if err != nil {
			t.Fatal(err)
		}
		item := readTelegramStatusItem(context.Background(), telegramPollConfig{RegistryDir: reg, DaemonQuery: inspectDaemon}, entries.Entries[0], time.Now())
		if !item.CanPause || !item.CanStop || item.CanResume || item.NoResume != telegram.NoResumeUnavailable {
			t.Errorf("%+v", item)
		}
		_, review, _ := runClientReview(t, "review", "resume", "--loop", key, "--directory", reg, "--json")
		if review.Preview != nil {
			code, reply, _ := runClientReview(t, "apply", "resume", "--loop", key, "--expect", review.Preview.Expect, "--directory", reg, "--json")
			if code == exitOK || reply.Result == nil || reply.Result.Outcome == "done" {
				t.Errorf("resumed: %+v", reply)
			}
		}
		if !holdsOf(t, dir).AwaitingUser {
			t.Error("the hold was cleared")
		}
	})
}

func TestTheRecordedLoopNameIsUsedWithTheRecordedStateFolder(t *testing.T) {
	f := laneFixture(t)
	dir := filepath.Join(f.dir, "state")
	recordedBeforeAnEdit(t, f.cfg, dir, configChangedNote)
	nameStateDir(t, f.cfg, filepath.Join(t.TempDir(), "other"))
	editAsTheAgent(t, f.cfg, "name: example-loop", "name: example-renamed")
	code, out, errs := f.run("stop")
	events, _ := os.ReadFile(filepath.Join(dir, state.LogName))
	if code != exitOK || strings.Contains(out+string(events), "example-renamed") || !strings.Contains(out, "example-loop: ") {
		t.Errorf("%d %s %s", code, out, errs)
	}
}

func TestAHoldSaysItWasNotSavedWithALocalControlRecord(t *testing.T) {
	for _, command := range []string{"stop", "pause"} {
		t.Run(command, func(t *testing.T) {
			f := localFixtureAt(t)
			recordedBeforeAnEdit(t, f.cfg, mustLoad(t, f.cfg).Loop.StateDir, configChangedNote)
			write(t, f.cfg, "loop: [\n", 0o600)
			write(t, filepath.Join(f.runtime, control.FileName), string(f.wire[:len(f.wire)-1]), 0o600)
			var out, errs bytes.Buffer
			code := run(context.Background(), []string{command, "-c", f.cfg}, &out, &errs)
			if code != exitFailed || !strings.Contains(errs.String(), "the "+command+" was not saved") || strings.Contains(errs.String(), "on record is used") {
				t.Errorf("%d %s%s", code, &out, &errs)
			}
		})
	}
}

func TestAnArchivedLoopWithAnUnloadedConfigurationOffersNothing(t *testing.T) {
	f := laneFixture(t)
	dir := filepath.Join(f.dir, "state")
	reg, _ := laneRegistry(t, f)
	for _, command := range []string{"pause", "archive"} {
		if code, out, errs := f.run(command); code != exitOK {
			t.Fatal(out, errs)
		}
	}
	recordedBeforeAnEdit(t, f.cfg, dir, configChangedNote)
	write(t, f.cfg, "loop: [\n", 0o600)
	reader := &dockReader{directory: reg, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon, ctx: context.Background()}
	if loops := reader.read(context.Background(), false).Loops; len(loops) != 1 || loops[0].Archived == nil || len(loops[0].Can) != 0 {
		t.Errorf("%+v", loops)
	}
}
