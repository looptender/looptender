//go:build darwin || linux

package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

func unloadable() map[string]func(t *testing.T, f *fixture) {
	return map[string]func(t *testing.T, f *fixture){
		"does not parse": func(t *testing.T, f *fixture) { editAsTheAgent(t, f.cfg, "loop:\n", "loop: [\n") },
		"deleted": func(t *testing.T, f *fixture) {
			if err := os.Remove(f.cfg); err != nil {
				t.Fatal(err)
			}
		},
		"fallbacks do not parse": func(t *testing.T, f *fixture) { write(t, filepath.Join(f.dir, "fallbacks.yaml"), "[", 0o600) },
	}
}

func registeredByDefault(t *testing.T, f *fixture) (string, string) {
	t.Helper()
	reg := os.Getenv(registryDirEnv)
	entries, err := registry.Load(reg)
	if err != nil || len(entries.Entries) != 1 {
		t.Fatalf("%+v %v", entries, err)
	}
	return reg, entries.Entries[0].ID
}

func TestAnUnloadedConfigurationWithoutARecordUsesTheRegisteredStateFolder(t *testing.T) {
	for name, edit := range unloadable() {
		for _, args := range [][]string{{"stop"}, {"stop", "--immediately"}, {"stop", "--lanes"}, {"pause"}} {
			t.Run(strings.Join(args, " ")+" "+name, func(t *testing.T) {
				ownWritableHome(t)
				f := laneFixture(t)
				forgetRecord(t, f.cfg)
				edit(t, f)
				code, out, errs := f.run(args...)
				ctl := holdsOf(t, filepath.Join(f.dir, "state"))
				if code != exitOK || ctl.Stop != (args[0] == "stop") || ctl.Paused != (args[0] == "pause") || !strings.Contains(errs, "is used: ") || keptOutside(t, f.cfg) != (name != "fallbacks do not parse") {
					t.Errorf("%d %+v %s%s", code, ctl, out, errs)
				}
				if calls := stopCalls(f); len(calls) != 0 {
					t.Errorf("BB was asked to stop %q", calls)
				}
			})
		}
		t.Run("status "+name, func(t *testing.T) {
			ownWritableHome(t)
			f := laneFixture(t)
			forgetRecord(t, f.cfg)
			if code, _, errs := f.run("pause"); code != exitOK {
				t.Fatal(errs)
			}
			edit(t, f)
			if code, out, errs := f.run("status"); code != exitOK || !strings.Contains(out, "paused") {
				t.Errorf("%d %s%s", code, out, errs)
			}
		})
		t.Run("client and Studio "+name, func(t *testing.T) {
			ownWritableHome(t)
			f := laneFixture(t)
			forgetRecord(t, f.cfg)
			reg, id := registeredByDefault(t, f)
			edit(t, f)
			reader := &dockReader{directory: reg, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon, ctx: context.Background()}
			if loops := reader.read(context.Background(), false).Loops; len(loops) != 1 || !slices.Equal(loops[0].Can, []string{"pause", "stop"}) {
				t.Errorf("%+v", loops)
			}
			for _, operation := range []string{"pause", "stop"} {
				if r, code := applyClientHold(context.Background(), reg, id, operation); code != exitOK || r.ControlSave != "confirmed" {
					t.Errorf("%d %+v", code, r)
				}
			}
			if ctl := holdsOf(t, filepath.Join(f.dir, "state")); !ctl.Stop || !ctl.Paused {
				t.Errorf("%+v", ctl)
			}
		})
	}
}

func TestAnUnloadedConfigurationTakesOnlyHolds(t *testing.T) {
	for name, edit := range unloadable() {
		for _, command := range []string{"resume", "enable", "complete", "await-user"} {
			t.Run(command+" "+name, func(t *testing.T) {
				f := laneFixture(t)
				if code, _, errs := f.run("stop"); code != exitOK {
					t.Fatal(errs)
				}
				path := filepath.Join(f.dir, "state", control.FileName)
				before, _ := os.ReadFile(path)
				edit(t, f)
				if code, out, errs := f.run(command); code == exitOK {
					t.Errorf("%s%s", out, errs)
				}
				if after, _ := os.ReadFile(path); string(after) != string(before) {
					t.Errorf("%s", after)
				}
			})
		}
	}
}

func TestAHoldForAnUnloadedConfigurationNobodyRegisteredIsSavedOutside(t *testing.T) {
	ownWritableHome(t)
	f := laneFixture(t)
	t.Setenv(registryDirEnv, filepath.Join(t.TempDir(), "registry"))
	write(t, f.cfg, "loop: [\n", 0o600)
	if code, _, errs := f.run("stop"); code != exitOK || !keptOutside(t, f.cfg) || !strings.Contains(errs, "saved outside them") || holdsOf(t, filepath.Join(f.dir, "state")).Stop {
		t.Errorf("%d %s", code, errs)
	}
}

func TestAConfigurationThatNamesAnotherThreadOffersPauseAndStop(t *testing.T) {
	for _, recorded := range []bool{true, false} {
		f := laneFixture(t)
		dir := filepath.Join(f.dir, "state")
		reg, id := registeredByDefault(t, f)
		if _, err := control.Update(dir, func(ctl *control.File) { ctl.AwaitingUser, ctl.BBTarget = true, "thr_primary" }); err != nil {
			t.Fatal(err)
		}
		if recorded {
			recordedBeforeAnEdit(t, f.cfg, dir, configChangedNote)
		}
		editAsTheAgent(t, f.cfg, "thr_primary", "thr_other")
		reader := &dockReader{directory: reg, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon, ctx: context.Background()}
		loops := reader.read(context.Background(), false).Loops
		if len(loops) != 1 || !slices.Equal(loops[0].Can, []string{"pause", "stop"}) || loops[0].Evidence != "partial" {
			t.Fatalf("%+v", loops)
		}
		if r, code := applyClientHold(context.Background(), reg, id, "stop"); code != exitOK || !holdsOf(t, dir).Stop {
			t.Errorf("%d %+v", code, r)
		}
		_, review, _ := runClientReview(t, "review", "resume", "--loop", dockKey(id), "--directory", reg, "--json")
		if review.Preview != nil {
			_, _, _ = runClientReview(t, "apply", "resume", "--loop", dockKey(id), "--expect", review.Preview.Expect, "--directory", reg, "--json")
		}
		if ctl := holdsOf(t, dir); !ctl.AwaitingUser || !ctl.Stop {
			t.Errorf("a hold was cleared: %+v", ctl)
		}
	}
}

func TestAHoldDoesNotFollowALinkInPlaceOfTheRegisteredStateFolder(t *testing.T) {
	for name, edit := range unloadable() {
		for _, args := range [][]string{{"stop"}, {"stop", "--immediately"}, {"pause"}, {"client", "stop"}, {"client", "pause"}} {
			t.Run(strings.Join(args, " ")+" "+name, func(t *testing.T) {
				ownWritableHome(t)
				f := laneFixture(t)
				reg, id := registeredByDefault(t, f)
				other := filepath.Join(t.TempDir(), "other-loop")
				if err := control.Save(other, control.File{Enabled: true}); err != nil {
					t.Fatal(err)
				}
				edit(t, f)
				state := filepath.Join(f.dir, "state")
				if err := os.Rename(state, state+"-moved"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(other, state); err != nil {
					t.Fatal(err)
				}
				code := exitOK
				if args[0] == "client" {
					_, code = applyClientHold(context.Background(), reg, id, args[1])
				} else {
					code, _, _ = f.run(args...)
				}
				if ctl := holdsOf(t, other); !keptOutside(t, f.cfg) || (code == exitOK) != !slices.Contains(args, "--immediately") || ctl.Stop || ctl.Paused {
					t.Errorf("%d %+v", code, ctl)
				}
			})
		}
	}
}
