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
	"github.com/looptender/looptender/internal/telegram"
)

func holdWays() [][]string {
	return [][]string{{"stop"}, {"stop", "--immediately"}, {"pause"}, {"client", "stop"}, {"client", "pause"}}
}

func holdOn(t *testing.T, f *fixture, args []string) (int, string) {
	t.Helper()
	if args[0] != "client" {
		code, out, errs := f.run(args...)
		return code, out + errs
	}
	reg := os.Getenv(registryDirEnv)
	entries, err := registry.Load(reg)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(entries.Entries, func(e registry.Entry) bool { return e.ConfigPath == f.cfg })
	if i < 0 {
		t.Fatalf("%+v", entries)
	}
	r, code := applyClientHold(context.Background(), reg, entries.Entries[i].ID, args[1])
	return code, panelOutcome(args[1], r).Text
}

func heldIn(t *testing.T, dir string, args []string) bool {
	t.Helper()
	ctl := holdsOf(t, dir)
	if slices.Contains(args, "pause") {
		return ctl.Paused
	}
	return ctl.Stop
}

func TestAHoldReachesTheFolderTheRepairedConfigurationNames(t *testing.T) {
	for name, edit := range unloadable() {
		for _, args := range holdWays() {
			t.Run(strings.Join(args, " ")+" "+name, func(t *testing.T) {
				ownWritableHome(t)
				f := laneFixture(t)
				nameStateDir(t, f.cfg, "later")
				if code, out, errs := f.run("enable"); code != exitOK {
					t.Fatal(out, errs)
				}
				forgetRecord(t, f.cfg)
				before, err := os.ReadFile(f.cfg)
				if err != nil {
					t.Fatal(err)
				}
				routes, err := os.ReadFile(filepath.Join(f.dir, "fallbacks.yaml"))
				if err != nil {
					t.Fatal(err)
				}
				edit(t, f)
				code, text := holdOn(t, f, args)
				if code != exitOK && !slices.Contains(args, "--immediately") || !keptOutside(t, f.cfg) && !heldIn(t, filepath.Join(f.dir, "later"), args) {
					t.Fatalf("%d %s", code, text)
				}
				write(t, f.cfg, string(before), 0o600)
				write(t, filepath.Join(f.dir, "fallbacks.yaml"), string(routes), 0o600)
				f.run("tick")
				if !heldIn(t, filepath.Join(f.dir, "later"), args) || strings.Contains(f.read("calls"), "thread tell") {
					t.Errorf("the repaired configuration's loop is not held: %s", text)
				}
			})
		}
	}
}

func TestAHoldThatCannotBeSavedOutsideTooIsNotReportedAsSaved(t *testing.T) {
	for _, args := range holdWays() {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			ownWritableHome(t)
			f := laneFixture(t)
			forgetRecord(t, f.cfg)
			file, err := savedHoldFile(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Dir(file)
			if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
				t.Fatal(err)
			}
			write(t, dir, "in the way", 0o600)
			write(t, f.cfg, "loop: [\n", 0o600)
			if code, text := holdOn(t, f, args); code == exitOK || !strings.Contains(text, "could not be saved outside") {
				t.Errorf("%d %s", code, text)
			}
			if !heldIn(t, filepath.Join(f.dir, "state"), args) {
				t.Error("not saved in the registered folder")
			}
		})
	}
}

func twoLoops(t *testing.T, firstRegistered string) (a, b *fixture) {
	t.Helper()
	ownWritableHome(t)
	a, b = laneFixture(t), laneFixture(t)
	editAsTheAgent(t, b.cfg, "name: example-loop", "name: other-loop")
	reg := filepath.Join(t.TempDir(), "registry")
	t.Setenv(registryDirEnv, reg)
	order := []*fixture{a, b}
	if firstRegistered == "other" {
		order = []*fixture{b, a}
	}
	for _, f := range order {
		name := "example-loop"
		if f == b {
			name = "other-loop"
		}
		dir, err := canonicalFuturePath(filepath.Join(f.dir, "state"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := registry.Add(reg, name, f.cfg, dir); err != nil {
			t.Fatal(err)
		}
		forgetRecord(t, f.cfg)
	}
	return a, b
}

func TestAHoldStaysWithTheLoopWhoseFileBecameALinkToAnother(t *testing.T) {
	for _, first := range []string{"own", "other"} {
		for _, broken := range []bool{true, false} {
			for _, args := range holdWays() {
				name := strings.Join(args, " ") + " " + first + " registered first"
				if broken {
					name += " and the other file does not load"
				}
				t.Run(name, func(t *testing.T) {
					a, b := twoLoops(t, first)
					own := a.cfg + ".own"
					if err := os.Rename(a.cfg, own); err != nil {
						t.Fatal(err)
					}
					theirs, err := os.ReadFile(b.cfg)
					if err != nil {
						t.Fatal(err)
					}
					if broken {
						write(t, b.cfg, "loop: [\n", 0o600)
					}
					leadTo(t, a.cfg, b.cfg)
					before := folderContents(t, filepath.Join(b.dir, "state"))
					code, text := holdOn(t, a, args)
					if code != exitOK && !slices.Contains(args, "--immediately") {
						t.Errorf("%d %s", code, text)
					}
					if folderContents(t, filepath.Join(b.dir, "state")) != before {
						t.Errorf("the other loop's folder was changed: %s", text)
					}
					if keptOutside(t, b.cfg) {
						t.Error("the other loop is held")
					}
					write(t, b.cfg, string(theirs), 0o600)
					a.run("tick")
					if strings.Contains(a.read("calls")+b.read("calls"), "thread tell") {
						t.Error("a check of the linked file sent something")
					}
					if ctl := holdsOf(t, filepath.Join(b.dir, "state")); ctl.Stop || ctl.Paused {
						t.Errorf("a check held the other loop: %+v", ctl)
					}
					if err := os.Remove(a.cfg); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(own, a.cfg); err != nil {
						t.Fatal(err)
					}
					a.run("tick")
					if !heldIn(t, filepath.Join(a.dir, "state"), args) || strings.Contains(a.read("calls"), "thread tell") {
						t.Errorf("the loop is not held once its own file is back: %s", text)
					}
				})
			}
		}
	}
}

func TestAHoldStaysWithTheLoopWhenAnUnloadedFileNamesAnotherLoopsFolder(t *testing.T) {
	for _, args := range holdWays() {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			a, b := twoLoops(t, "other")
			before := folderContents(t, filepath.Join(b.dir, "state"))
			nameStateDir(t, a.cfg, filepath.Join(b.dir, "state"))
			write(t, filepath.Join(a.dir, "fallbacks.yaml"), "[", 0o600)
			code, text := holdOn(t, a, args)
			if folderContents(t, filepath.Join(b.dir, "state")) != before {
				t.Errorf("the other loop's folder was changed: %d %s", code, text)
			}
			if !keptOutside(t, a.cfg) && !heldIn(t, filepath.Join(a.dir, "state"), args) {
				t.Errorf("not saved: %d %s", code, text)
			}
		})
	}
}

func movedLoop(t *testing.T) (*fixture, string, string) {
	t.Helper()
	f := laneFixture(t)
	reg, id := registeredByDefault(t, f)
	if _, err := control.Update(filepath.Join(f.dir, "state"), func(ctl *control.File) { ctl.BBTarget = "thr_moved" }); err != nil {
		t.Fatal(err)
	}
	return f, reg, id
}

func saysTheTurnGoesOn(t *testing.T, text string) {
	t.Helper()
	for _, not := range []string{"next check carries out", "left to the loop's checks", "or the next one carries it out"} {
		if strings.Contains(text, not) {
			t.Errorf("%q is in %s", not, text)
		}
	}
	if !strings.Contains(text, stopTargetLine) || !strings.Contains(text, stopTargetEndIt) {
		t.Errorf("%s", text)
	}
}

func TestAStopOfALoopWhoseFileNamesAnotherConversationSaysTheTurnGoesOn(t *testing.T) {
	for _, args := range [][]string{{"stop"}, {"stop", "--lanes"}, {"stop", "--immediately"}, {"stop", "--lanes", "--immediately"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f, _, _ := movedLoop(t)
			code, out, errs := f.run(args...)
			want := exitOK
			if slices.Contains(args, "--immediately") {
				want = exitFailed
			}
			if code != want {
				t.Errorf("%d %s%s", code, out, errs)
			}
			saysTheTurnGoesOn(t, out)
			f.run("tick")
			if calls := stopCalls(f); len(calls) != 0 || !holdsOf(t, filepath.Join(f.dir, "state")).Stop {
				t.Errorf("asked %q", calls)
			}
		})
	}
	t.Run("client", func(t *testing.T) {
		_, reg, id := movedLoop(t)
		r, code := applyClientHold(context.Background(), reg, id, "stop")
		if code != exitOK || r.LeftBecause != targetChangedReason || r.CarriedOut != "saved_only" {
			t.Errorf("%d %+v", code, r)
		}
		saysTheTurnGoesOn(t, panelOutcome("stop", r).Text)
		_, text := formatTelegramHoldOutcome(telegram.ActionStop, r, code)
		saysTheTurnGoesOn(t, text)
	})
	for _, key := range []string{"one loop", panelGroupKey} {
		t.Run("Studio "+key, func(t *testing.T) {
			f, reg, id := movedLoop(t)
			c := (&runningTurn{fixture: f, reg: reg}).studio(t)
			loop := key
			if key != panelGroupKey {
				loop = dockKey(id)
			}
			prep := c.prepareAs("example-session", loop, "stop", true)
			if prep.Preview == nil {
				t.Fatalf("%+v", prep)
			}
			review := strings.Join(reviewTexts(append(slices.Clone(prep.Preview.Lines), prep.Preview.Details...)), "\n")
			done := c.confirm("example-session", loop, "stop", prep.Preview.Form, holdOptions{})
			if done.Result == nil {
				t.Fatalf("%+v", done)
			}
			result := done.Result.Text + "\n" + strings.Join(done.Result.Lines, "\n")
			if loop != panelGroupKey {
				saysTheTurnGoesOn(t, review)
				saysTheTurnGoesOn(t, result)
			} else if !strings.Contains(review, "names another conversation") || !strings.Contains(result, "names another conversation") || strings.Contains(review+result, "stopped now.") {
				t.Errorf("%s\n%s", review, result)
			}
			if len(stopCalls(f)) != 0 || !holdsOf(t, filepath.Join(f.dir, "state")).Stop {
				t.Errorf("asked %q", stopCalls(f))
			}
		})
	}
}
