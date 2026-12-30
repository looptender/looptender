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

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

func recordOnlyFallbacks(t *testing.T, f *fixture, stateDir, sum string) string {
	t.Helper()
	dir, old := t.TempDir(), configRecordDir
	configRecordDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { configRecordDir = old })
	fallbacks := filepath.Join(f.dir, "fallbacks.yaml")
	if sum == "" {
		sum, _ = mustLoad(t, f.cfg).SourceSum(fallbacks)
	}
	record := configRecord{Version: 1, Loop: "example-loop", StateDir: stateDir, Files: []recordedFile{{Role: fallbacksFileRole, Path: fallbacks, SHA256: sum}}}
	if err := record.save(f.cfg); err != nil {
		t.Fatal(err)
	}
	return fallbacks
}

func eachChangedRouteFile(t *testing.T, check func(t *testing.T, f *fixture, earlier, now string)) {
	for name, change := range map[string]func(string) error{
		"edited":         func(string) error { return nil },
		"does not parse": func(path string) error { return os.WriteFile(path, []byte("["), 0o600) },
		"deleted":        os.Remove,
	} {
		t.Run(name, func(t *testing.T) {
			f := laneFixture(t)
			earlier, now := filepath.Join(f.dir, "state"), filepath.Join(t.TempDir(), "moved")
			fallbacks := recordOnlyFallbacks(t, f, earlier, "earlier")
			nameStateDir(t, f.cfg, now)
			if _, err := control.Update(now, func(ctl *control.File) { ctl.Enabled = true }); err != nil {
				t.Fatal(err)
			}
			if err := change(fallbacks); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(filepath.Join(earlier, control.FileName))
			if err != nil {
				t.Fatal(err)
			}
			check(t, f, earlier, now)
			if after, _ := os.ReadFile(filepath.Join(earlier, control.FileName)); !bytes.Equal(before, after) {
				t.Errorf("the earlier state folder was written: %s", after)
			}
		})
	}
}

func TestAStateFolderAPersonMovedIsUsedWhenOnlyARouteFileChanged(t *testing.T) {
	for _, command := range []string{"stop", "pause"} {
		t.Run(command, func(t *testing.T) {
			eachChangedRouteFile(t, func(t *testing.T, f *fixture, _, now string) {
				code, _, errs := f.run(command)
				ctl := holdsOf(t, now)
				if code != exitOK || !ctl.Stop && !ctl.Paused || strings.Contains(errs, "Put state_dir back") || strings.Contains(errs, "state folder on record") {
					t.Errorf("%d %+v %s", code, ctl, errs)
				}
			})
		})
	}
	t.Run("status", func(t *testing.T) {
		eachChangedRouteFile(t, func(t *testing.T, f *fixture, _, now string) {
			if _, err := control.Update(now, func(ctl *control.File) { ctl.Paused = true }); err != nil {
				t.Fatal(err)
			}
			if code, out, errs := f.run("status"); code != exitOK || !strings.Contains(out, "paused") {
				t.Errorf("%d %s %s", code, out, errs)
			}
		})
	})
	t.Run("check", func(t *testing.T) {
		eachChangedRouteFile(t, func(t *testing.T, f *fixture, _, now string) {
			f.run("tick")
			if ctl := holdsOf(t, now); !ctl.AwaitingUser {
				t.Errorf("not held: %+v", ctl)
			}
		})
	})
	t.Run("client", func(t *testing.T) {
		eachChangedRouteFile(t, func(t *testing.T, f *fixture, _, now string) {
			dir, err := canonicalFuturePath(now)
			if err != nil {
				t.Fatal(err)
			}
			reg := filepath.Join(t.TempDir(), "registry")
			entry, err := registry.Add(reg, "example-loop", f.cfg, dir)
			if err != nil {
				t.Fatal(err)
			}
			if r, code := applyClientHold(context.Background(), reg, entry.ID, "stop"); code != exitOK || !holdsOf(t, now).Stop {
				t.Errorf("%d %+v", code, r)
			}
		})
	})
}

func TestAStopIsSavedWithAnUnreadableRecordAndABrokenRouteFile(t *testing.T) {
	f := laneFixture(t)
	recordedBeforeAnEdit(t, f.cfg, filepath.Join(f.dir, "state"), configUnreadableNote)
	write(t, filepath.Join(f.dir, "fallbacks.yaml"), "[", 0o600)
	if code, _, errs := f.run("stop"); code != exitOK || !holdsOf(t, filepath.Join(f.dir, "state")).Stop || !strings.Contains(errs, "cannot be read") {
		t.Errorf("%d %s", code, errs)
	}
}

func TestARecordFollowsAStateFolderAPersonMoved(t *testing.T) {
	f := laneFixture(t)
	recordOnlyFallbacks(t, f, filepath.Join(f.dir, "state"), "")
	now := filepath.Join(t.TempDir(), "moved")
	nameStateDir(t, f.cfg, now)
	var out, errs bytes.Buffer
	recordConfigLocation(env{context.Background(), &out, &errs}, mustLoad(t, f.cfg))
	if r := loadConfigRecord(f.cfg); r == nil || !samePath(r.StateDir, now) {
		t.Fatalf("%+v", r)
	}
	if err := os.Remove(f.cfg); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := f.run("stop"); code != exitOK || !holdsOf(t, now).Stop {
		t.Errorf("%d %s", code, errs)
	}
}

func TestCommandsThatWriteRefuseAnotherStateFolder(t *testing.T) {
	for _, args := range [][]string{
		{"resume"}, {"resume", "--keep-stop"}, {"await-user"}, {"await-user", "--withdraw"}, {"complete"}, {"enable"}, {"disable"},
		{"archive"}, {"unarchive"}, {"display-name", "Example"}, {"wait", "--until", "network"}, {"retarget", "primary"},
		{"session reset"}, {"session clear-unconfirmed"}, {"report flush"}, {"report resume"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			f := laneFixture(t)
			second := filepath.Join(t.TempDir(), "example-second")
			if _, err := control.Update(second, func(ctl *control.File) { ctl.Enabled, ctl.Stop = true, true }); err != nil {
				t.Fatal(err)
			}
			recordedBeforeAnEdit(t, f.cfg, filepath.Join(f.dir, "state"), configChangedNote)
			nameStateDir(t, f.cfg, second)
			before, names := folderContent(t, second), folderNames(t, second)
			line := append(strings.Fields(args[0]), args[1:]...)
			code, out, errs := f.run(line...)
			if code != exitFailed || !strings.Contains(errs, args[0]+" refused: ") {
				t.Errorf("%d %s %s", code, out, errs)
			}
			if !bytes.Equal(before, folderContent(t, second)) || !slices.Equal(names, folderNames(t, second)) {
				t.Errorf("the second loop's folder was written: %s %q", folderContent(t, second), folderNames(t, second))
			}
		})
	}
}

func folderContent(t *testing.T, dir string) []byte {
	t.Helper()
	var all []byte
	for _, name := range folderNames(t, dir) {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		all = append(append(all, name...), raw...)
	}
	return all
}

func TestADeletedConfigurationHoldsTheLoop(t *testing.T) {
	remove := func(t *testing.T, f *fixture) {
		t.Helper()
		if err := os.Remove(f.cfg); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("held", func(t *testing.T) {
		f := laneFixture(t)
		dir := filepath.Join(f.dir, "state")
		recordedBeforeAnEdit(t, f.cfg, dir, configChangedNote)
		remove(t, f)
		if code, _, errs := f.run("tick"); code != exitSkipped || !strings.Contains(errs, "put your copy back") {
			t.Errorf("%d %s", code, errs)
		}
		if ctl := holdsOf(t, dir); !ctl.AwaitingUser || ctl.Note != configGoneNote {
			t.Errorf("%+v", ctl)
		}
	})
	t.Run("after a move", func(t *testing.T) {
		f := laneFixture(t)
		dir := filepath.Join(f.dir, "state")
		recordedBeforeAnEdit(t, f.cfg, dir, configChangedNote)
		if code, out, errs := f.run("config", "move", "--to", filepath.Join(t.TempDir(), "elsewhere")); code != exitOK {
			t.Fatal(out, errs)
		}
		remove(t, f)
		if code, _, errs := f.run("tick"); code != exitUsage || holdsOf(t, dir).AwaitingUser {
			t.Errorf("%d %s", code, errs)
		}
	})
	t.Run("without a state folder", func(t *testing.T) {
		f := laneFixture(t)
		dir := filepath.Join(t.TempDir(), "gone")
		recordedBeforeAnEdit(t, f.cfg, dir, configChangedNote)
		remove(t, f)
		if code, _, errs := f.run("tick"); code != exitUsage || exists(dir) {
			t.Errorf("%d %s", code, errs)
		}
	})
}

func TestAPauseFreezesADamagedControlRecordWithoutItsConfiguration(t *testing.T) {
	f := laneFixture(t)
	dir := filepath.Join(f.dir, "state")
	recordedBeforeAnEdit(t, f.cfg, dir, configChangedNote)
	write(t, f.cfg, "loop: [\n", 0o600)
	write(t, filepath.Join(dir, control.FileName), `{"enabled":true,`, 0o600)
	for range 2 {
		if code, out, errs := f.run("pause"); code != exitOK || !strings.Contains(out, "restrictive freeze persisted") {
			t.Fatalf("%d %s %s", code, out, errs)
		}
	}
	if problem, _ := controlFreezeDiagnostic(mustRecordedConfig(t, f.cfg)); problem != "frozen_control" {
		t.Error(problem)
	}
}

func TestAStopSaysWhenTheRegistryNamesAnotherStateFolder(t *testing.T) {
	f := laneFixture(t)
	dir := filepath.Join(f.dir, "state")
	recordedBeforeAnEdit(t, f.cfg, dir, configChangedNote)
	reg := t.TempDir()
	t.Setenv(registryDirEnv, filepath.Join(reg, "registry"))
	registered := filepath.Join(reg, "registered")
	link := filepath.Join(reg, "link")
	if err := os.Symlink(filepath.Dir(f.cfg), link); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(link, filepath.Base(f.cfg))
	folder, err := canonicalFuturePath(registered)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Add(filepath.Join(reg, "registry"), "example-loop", linked, folder); err != nil {
		t.Fatal(err)
	}
	write(t, f.cfg, "loop: [\n", 0o600)
	if code, _, errs := f.run("stop"); code != exitOK || !holdsOf(t, dir).Stop || !strings.Contains(errs, "registry names another state folder") || !strings.Contains(errs, folder) || exists(registered) {
		t.Errorf("%d %s", code, errs)
	}
}

func mustRecordedConfig(t *testing.T, path string) *config.Config {
	t.Helper()
	cfg, _ := recordedStateConfig(path, nil)
	if cfg == nil {
		t.Fatal("no recorded configuration")
	}
	return cfg
}
