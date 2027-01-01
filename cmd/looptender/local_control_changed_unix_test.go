//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
)

func localEdits() map[string]func(t *testing.T, path string) {
	return map[string]func(t *testing.T, path string){
		"edited":               func(t *testing.T, path string) { editAsTheAgent(t, path, "prompt: Example.", "prompt: Other.") },
		"another agent":        func(t *testing.T, path string) { nameCodexAgent(t, path) },
		"another state folder": func(t *testing.T, path string) { nameStateDir(t, path, filepath.Join(filepath.Dir(path), "other")) },
		"does not parse":       func(t *testing.T, path string) { write(t, path, "loop: [\n", 0o600) },
		"deleted": func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		},
		"replaced by a link": func(t *testing.T, path string) {
			if err := os.Rename(path, path+".other"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(path+".other", path); err != nil {
				t.Fatal(err)
			}
		},
	}
}

func nameCodexAgent(t *testing.T, path string) {
	t.Helper()
	editAsTheAgent(t, path, "adapter: antigravity\n  antigravity:", "adapter: codex\n  codex:")
}

func localGates(t *testing.T, f localFixture) control.File {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.runtime, control.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := control.DecodeLocalControl(raw); err != nil {
		t.Fatal(err)
	}
	var wire []json.RawMessage
	var gates control.File
	if json.Unmarshal(raw, &wire) != nil || json.Unmarshal(wire[1], &gates) != nil {
		t.Fatalf("%s", raw)
	}
	return gates
}

func TestAHoldIsSavedWithALocalControlRecordWhenTheConfigurationChanged(t *testing.T) {
	for name, edit := range localEdits() {
		for _, command := range []string{"stop", "pause"} {
			t.Run(command+" "+name, func(t *testing.T) {
				f := localFixtureAt(t)
				before := localGates(t, f)
				recordedBeforeAnEdit(t, f.cfg, f.runtime, configChangedNote)
				edit(t, f.cfg)
				localInvoke(t, exitOK, command, "-c", f.cfg)
				want := before
				if command == "stop" {
					want.Stop = true
				} else {
					want.Paused = true
				}
				if got := localGates(t, f); !slices.Equal([]bool{got.Paused, got.Stop, got.AwaitingUser, got.Completed, got.Enabled}, []bool{want.Paused, want.Stop, want.AwaitingUser, want.Completed, want.Enabled}) {
					t.Errorf("%+v", got)
				}
			})
		}
	}
}

func TestAClientHoldIsSavedWithALocalControlRecordWhenTheConfigurationChanged(t *testing.T) {
	for name, edit := range localEdits() {
		for _, operation := range []string{"stop", "pause"} {
			t.Run(operation+" "+name, func(t *testing.T) {
				f := localFixtureAt(t)
				reg := filepath.Join(t.TempDir(), "registry")
				entry, err := registry.Add(reg, "example-loop", f.cfg, f.runtime)
				if err != nil {
					t.Fatal(err)
				}
				recordedBeforeAnEdit(t, f.cfg, f.runtime, configChangedNote)
				edit(t, f.cfg)
				r, code := applyClientHold(context.Background(), reg, entry.ID, operation)
				got := localGates(t, f)
				if code != exitOK || r.ControlSave != "confirmed" || got.Stop != (operation == "stop") || got.Paused != (operation == "pause") {
					t.Errorf("%d %+v %+v", code, r, got)
				}
			})
		}
	}
}

func TestALocalControlRecordStaysOutOfReachOfOtherCommands(t *testing.T) {
	for name, edit := range localEdits() {
		for _, command := range []string{"resume", "enable", "complete", "await-user", "disable"} {
			t.Run(command+" "+name, func(t *testing.T) {
				f := localFixtureAt(t)
				recordedBeforeAnEdit(t, f.cfg, f.runtime, configChangedNote)
				edit(t, f.cfg)
				var out, errs bytes.Buffer
				if code := run(context.Background(), []string{command, "-c", f.cfg}, &out, &errs); code == exitOK {
					t.Errorf("%s%s", &out, &errs)
				}
				raw, err := os.ReadFile(filepath.Join(f.runtime, control.FileName))
				if err != nil || !bytes.Equal(raw, f.wire) {
					t.Errorf("the record changed: %s %v", raw, err)
				}
			})
		}
	}
}

func TestAHoldLeavesTheLocalControlRecordOfAnotherConfiguration(t *testing.T) {
	ownWritableHome(t)
	f := localFixtureAt(t)
	raw, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	second := filepath.Join(filepath.Dir(f.cfg), "second.yaml")
	write(t, second, strings.Replace(string(raw), "name: example-loop", "name: example-second", 1), 0o600)
	recordedBeforeAnEdit(t, second, f.runtime, configChangedNote)
	for _, command := range []string{"stop", "pause"} {
		var out, errs bytes.Buffer
		if code := run(context.Background(), []string{command, "-c", second}, &out, &errs); code != exitOK || !keptOutside(t, second) {
			t.Errorf("%d %s%s", code, &out, &errs)
		}
	}
	if now, err := os.ReadFile(filepath.Join(f.runtime, control.FileName)); err != nil || !bytes.Equal(now, f.wire) {
		t.Errorf("the record changed: %s %v", now, err)
	}
}

func TestAHoldIsSavedWithALocalControlRecordAfterAConfigurationMove(t *testing.T) {
	f := localFixtureAt(t)
	reg := filepath.Join(t.TempDir(), "registry")
	t.Setenv(registryDirEnv, reg)
	if _, err := registry.Add(reg, "example-loop", f.cfg, f.runtime); err != nil {
		t.Fatal(err)
	}
	recordedBeforeAnEdit(t, f.cfg, f.runtime, configChangedNote)
	to, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	localInvoke(t, exitOK, "config", "move", "-c", f.cfg, "--to", filepath.Join(to, "moved"))
	localInvoke(t, exitOK, "stop", "-c", filepath.Join(to, "moved", filepath.Base(f.cfg)))
	if !localGates(t, f).Stop {
		t.Error("not saved")
	}
}

func TestASavedHoldReachesALocalControlRecordOnceItsFolderIsKnown(t *testing.T) {
	for name, edit := range map[string]func(t *testing.T, path string){
		"unchanged":      func(*testing.T, string) {},
		"does not parse": localEdits()["does not parse"],
	} {
		t.Run(name, func(t *testing.T) {
			ownWritableHome(t)
			f := localFixtureAt(t)
			before := localGates(t, f)
			recordedBeforeAnEdit(t, f.cfg, f.runtime, configChangedNote)
			recordAsLoaded(t, f.cfg)
			aside := setAside(t, f.runtime)
			leadTo(t, f.runtime, freshLoopFolder(t))
			for _, command := range []string{"stop", "pause"} {
				localInvoke(t, exitOK, command, "-c", f.cfg)
			}
			if err := os.Remove(f.runtime); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(aside, f.runtime); err != nil {
				t.Fatal(err)
			}
			if localGates(t, f).Stop {
				t.Fatal("saved before the folder was known")
			}
			edit(t, f.cfg)
			var out, errs bytes.Buffer
			run(context.Background(), []string{"tick", "-c", f.cfg}, &out, &errs)
			got := localGates(t, f)
			if !got.Stop || !got.Paused || got.AwaitingUser != before.AwaitingUser || got.Completed != before.Completed || got.Enabled != before.Enabled {
				t.Errorf("%+v %s%s", got, &out, &errs)
			}
			out.Reset()
			errs.Reset()
			run(context.Background(), []string{"status", "-c", f.cfg}, &out, &errs)
			if text := out.String() + errs.String(); !strings.Contains(text, "a local control record, which resume does not change") || !strings.Contains(text, "--request --withdraw") || strings.Contains(text, "mv ") {
				t.Errorf("%s", text)
			}
			if g := gatesIn(f.runtime); !g.local || !g.hold(&savedHold{Stop: true, Paused: true}) {
				t.Errorf("%+v", g)
			}
		})
	}
}

func TestASavedHoldLeavesTheLocalControlRecordOfAnotherConfiguration(t *testing.T) {
	ownWritableHome(t)
	f := localFixtureAt(t)
	second := filepath.Join(filepath.Dir(f.cfg), "second.yaml")
	if _, _, err := saveHoldForLater(second, savedHold{Stop: true}); err != nil {
		t.Fatal(err)
	}
	h, _, err := loadSavedHold(second)
	if err != nil {
		t.Fatal(err)
	}
	if err := moveHoldIntoControls(context.Background(), second, f.runtime, nil, h); err == nil {
		t.Error("moved")
	}
	if now, err := os.ReadFile(filepath.Join(f.runtime, control.FileName)); err != nil || !bytes.Equal(now, f.wire) {
		t.Errorf("the record changed: %s %v", now, err)
	}
}

func TestAHoldOfALocalControlRecordEndsForThatLoopAloneByThePrintedCommands(t *testing.T) {
	ownWritableHome(t)
	asPerson(t)
	f := localFixtureAt(t)
	recordedBeforeAnEdit(t, f.cfg, f.runtime, configChangedNote)
	recordAsLoaded(t, f.cfg)
	held, err := lock.AcquireNamed(f.runtime, lock.Control)
	if err != nil {
		t.Fatal(err)
	}
	localInvoke(t, exitOK, "stop", "-c", f.cfg)
	held.Release()
	said := func(args ...string) string {
		var out, errs bytes.Buffer
		run(context.Background(), args, &out, &errs)
		return out.String() + errs.String()
	}
	said("tick", "-c", f.cfg)
	if !localGates(t, f).Stop {
		t.Fatal("not stopped")
	}
	text := said("status", "-c", f.cfg)
	enroll := []string{"local", "enroll", "-c", f.cfg}
	for _, want := range []string{"--request --withdraw", "--approve DIGEST", "resume -c " + commandQuote(f.cfg)} {
		if !strings.Contains(text, want) {
			t.Errorf("%q: %s", want, text)
		}
	}
	said(append(enroll, "--request", "--withdraw")...)
	digest := regexp.MustCompile(`[0-9a-f]{64}`).FindString(said(append(enroll, "--show")...))
	localInvoke(t, exitOK, append(enroll, "--approve", digest)...)
	localInvoke(t, exitOK, "resume", "-c", f.cfg)
	said(append(enroll, "--request", "--principal", "example-coordinator", "--enrollment-ref", "example:decision")...)
	asked := pendingEnrollRequests(f.runtime)
	if len(asked) != 1 {
		t.Fatalf("%+v", asked)
	}
	if _, err := applyLocalEnroll(t.Context(), mustLoad(t, f.cfg), f.runtime, asked[0].Digest(), func(string, control.LocalEnrollRequest) error { return nil }); err != nil {
		t.Fatal(err)
	}
	h, file, err := loadSavedHold(f.cfg)
	if err != nil || h == nil {
		t.Fatalf("%+v %v", h, err)
	}
	if err := moveHoldIntoControls(t.Context(), f.cfg, f.runtime, mustLoad(t, f.cfg), h); err != nil {
		t.Error(err)
	}
	said("tick", "-c", f.cfg)
	if localGates(t, f).Stop || !exists(file) {
		t.Error("held again, or the saved file is gone")
	}
}

func otherLocalLoop(t *testing.T) (a, b localFixture, reg string) {
	t.Helper()
	ownWritableHome(t)
	a, b = localFixtureAt(t), localFixtureAt(t)
	reg = filepath.Join(t.TempDir(), "registry")
	t.Setenv(registryDirEnv, reg)
	if _, err := registry.Add(reg, "other-loop", b.cfg, b.runtime); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Add(reg, "example-loop", a.cfg, a.runtime); err != nil {
		t.Fatal(err)
	}
	return a, b, reg
}

func TestAHoldWithALocalControlRecordStaysWithTheLoopWhoseFileBecameALink(t *testing.T) {
	for _, recorded := range []bool{true, false} {
		for _, command := range []string{"stop", "pause", "client stop", "client pause"} {
			name := command
			if recorded {
				name += " on record"
			}
			t.Run(name, func(t *testing.T) {
				a, b, reg := otherLocalLoop(t)
				if recorded {
					recordedBeforeAnEdit(t, a.cfg, a.runtime, configChangedNote)
				}
				if err := os.Rename(a.cfg, a.cfg+".own"); err != nil {
					t.Fatal(err)
				}
				leadTo(t, a.cfg, b.cfg)
				operation, client := strings.CutPrefix(command, "client ")
				if client {
					entries, err := registry.Load(reg)
					if err != nil {
						t.Fatal(err)
					}
					if r, code := applyClientHold(context.Background(), reg, entries.Entries[1].ID, operation); code != exitOK || r.ControlSave != "confirmed" {
						t.Errorf("%d %+v", code, r)
					}
				} else {
					localInvoke(t, exitOK, operation, "-c", a.cfg)
				}
				if raw, err := os.ReadFile(filepath.Join(b.runtime, control.FileName)); err != nil || !bytes.Equal(raw, b.wire) {
					t.Errorf("the other loop's control record was changed: %v", err)
				}
				if got := localGates(t, a); !keptOutside(t, a.cfg) && got.Stop != (operation == "stop") && got.Paused != (operation == "pause") {
					t.Errorf("not saved: %+v", got)
				}
			})
		}
	}
}

func TestALocalControlRecordOfAnotherFolderIsNotMatchedByTheRegistration(t *testing.T) {
	a, b := localFixtureAt(t), localFixtureAt(t)
	write(t, filepath.Join(a.runtime, control.FileName), strings.ReplaceAll(string(a.wire), a.cfg, b.cfg), 0o600)
	cfg := mustLoad(t, a.cfg)
	for _, c := range []struct {
		entry registry.Entry
		want  bool
	}{
		{registry.Entry{ConfigPath: a.cfg, StateDir: a.runtime}, true},
		{registry.Entry{ConfigPath: a.cfg, StateDir: b.runtime}, false},
		{registry.Entry{ConfigPath: b.cfg, StateDir: a.runtime}, false},
		{registry.Entry{}, false},
	} {
		req, local := configuredLocalHold(cfg, "stop", c.entry)
		if !local || (req.check != nil) != c.want {
			t.Errorf("%+v: %v %v", c.entry, local, req.check != nil)
		}
	}
}
