//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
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
			if text := out.String() + errs.String(); !strings.Contains(text, "a local control record, which resume does not change") || !strings.Contains(text, "mv ") {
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
