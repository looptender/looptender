//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

func recordOf(t *testing.T, path string) string {
	t.Helper()
	var all []string
	for _, name := range configRecordPaths(path) {
		if raw, err := os.ReadFile(name); err == nil {
			all = append(all, string(raw))
		}
	}
	return strings.Join(all, "\n")
}

func runArgs(args ...string) (int, string, string) {
	var out, errs bytes.Buffer
	code := run(context.Background(), args, &out, &errs)
	return code, out.String(), errs.String()
}

type linkedLoops struct {
	*fixture
	dir, second, secondDir, registry string
}

func newLinkedLoops(t *testing.T, secondRecorded bool) *linkedLoops {
	t.Helper()
	f := laneFixture(t)
	l := &linkedLoops{fixture: f, dir: filepath.Join(f.dir, "state"), registry: filepath.Join(t.TempDir(), "registry")}
	t.Setenv(registryDirEnv, l.registry)
	folder := filepath.Join(t.TempDir(), "second-project")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	folder, err := filepath.EvalSymlinks(folder)
	if err != nil {
		t.Fatal(err)
	}
	l.second, l.secondDir = filepath.Join(folder, filepath.Base(f.cfg)), filepath.Join(folder, "state")
	raw, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	write(t, l.second, strings.Replace(string(raw), "example-loop", "second-loop", 1), 0o600)
	nameStateDir(t, l.second, l.secondDir)
	routes, err := os.ReadFile(filepath.Join(f.dir, "fallbacks.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(folder, "fallbacks.yaml"), string(routes), 0o600)
	if _, err := control.Update(l.secondDir, func(ctl *control.File) { ctl.Enabled = true }); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{f.cfg, l.second} {
		if code, out, errs := registryRun(t, l.registry, "add", "-c", path); code != exitOK {
			t.Fatal(out, errs)
		}
	}
	recordedBeforeAnEdit(t, f.cfg, l.dir, configChangedNote)
	if secondRecorded {
		cfg := mustLoad(t, l.second)
		record := configRecord{Version: 1, Loop: "second-loop", StateDir: l.secondDir, Files: []recordedFile{{Role: configFileRole, Path: l.second, SHA256: cfg.SourceDigest()}}}
		if err := record.save(l.second); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

func TestAMoveThroughALinkLeavesAnotherLoopAsItIs(t *testing.T) {
	links := map[string]func(t *testing.T, l *linkedLoops){
		"linked file": func(t *testing.T, l *linkedLoops) {
			if err := os.Remove(l.cfg); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(l.second, l.cfg); err != nil {
				t.Fatal(err)
			}
		},
		"linked folder": func(t *testing.T, l *linkedLoops) {
			folder := filepath.Dir(l.cfg)
			if err := os.Rename(folder, folder+"-aside"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Dir(l.second), folder); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, link := range links {
		for _, recorded := range []bool{true, false} {
			title := name + " to a loop with a record"
			if !recorded {
				title = name + " to a registered loop without a record"
			}
			t.Run(title, func(t *testing.T) {
				l := newLinkedLoops(t, recorded)
				link(t, l)
				before := recordOf(t, l.second)
				to := filepath.Join(t.TempDir(), "copy")
				code, out, errs := l.run("config", "move", "--to", to)
				if code != exitFailed || !strings.Contains(errs, "link to another loop's configuration") || exists(to) {
					t.Errorf("%d %s %s", code, out, errs)
				}
				if after := recordOf(t, l.second); after != before {
					t.Errorf("the second loop's record changed:\n%s\n%s", before, after)
				}
				entries, err := registry.Load(l.registry)
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range entries.Entries {
					if e.Loop == "second-loop" && e.ConfigPath != l.second {
						t.Errorf("the second loop is registered with %s", e.ConfigPath)
					}
				}
				if _, changed := configChanged(mustLoad(t, l.second)); changed {
					t.Error("the second loop's unedited file counts as changed")
				}
				if code, out, errs := runArgs("stop", "-c", l.second); code != exitOK || !holdsOf(t, l.secondDir).Stop {
					t.Errorf("%d %s %s", code, out, errs)
				}
			})
		}
	}
}

func TestAMoveThroughALinkLeavesARecordOfALoopWithTheSameName(t *testing.T) {
	l := newLinkedLoops(t, false)
	record := configRecord{Version: 1, Loop: "example-loop", StateDir: l.secondDir, Files: []recordedFile{{Role: configFileRole, Path: l.second, SHA256: mustLoad(t, l.second).SourceDigest()}}}
	if err := record.save(l.second); err != nil {
		t.Fatal(err)
	}
	t.Setenv(registryDirEnv, filepath.Join(t.TempDir(), "empty"))
	folder := filepath.Dir(l.cfg)
	if err := os.Rename(folder, folder+"-aside"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(l.second), folder); err != nil {
		t.Fatal(err)
	}
	before := recordOf(t, l.second)
	code, out, errs := l.run("config", "move", "--to", filepath.Join(t.TempDir(), "copy"))
	if after := recordOf(t, l.second); after != before {
		t.Errorf("%d %s %s\n%s\n%s", code, out, errs, before, after)
	}
}

func TestAMoveThroughALinkToTheLoopsOwnFileIsNotedForBothNames(t *testing.T) {
	f := laneFixture(t)
	dir := filepath.Join(f.dir, "state")
	folder := filepath.Join(t.TempDir(), "example-link")
	if err := os.Symlink(filepath.Dir(f.cfg), folder); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(folder, filepath.Base(f.cfg))
	recordedBeforeAnEdit(t, link, dir, configChangedNote)
	if code, out, errs := runArgs("config", "move", "-c", link, "--to", filepath.Join(t.TempDir(), "copy")); code != exitOK {
		t.Fatal(out, errs)
	}
	if err := os.Remove(f.cfg); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, f.cfg} {
		if code, _, errs := runArgs("tick", "-c", path); code != exitUsage || holdsOf(t, dir).AwaitingUser {
			t.Errorf("%s: %d %s", path, code, errs)
		}
	}
}

func TestAConfigurationThatCannotBeReadHoldsTheLoop(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	for name, change := range map[string]func(path string) error{
		"no permission": func(path string) error { return os.Chmod(path, 0) },
		"a folder in its place": func(path string) error {
			if err := os.Remove(path); err != nil {
				return err
			}
			return os.Mkdir(path, 0o700)
		},
		"a link to itself": func(path string) error {
			if err := os.Remove(path); err != nil {
				return err
			}
			return os.Symlink(path, path)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := laneFixture(t)
			dir := filepath.Join(f.dir, "state")
			recordedBeforeAnEdit(t, f.cfg, dir, configChangedNote)
			if err := change(f.cfg); err != nil {
				t.Fatal(err)
			}
			if code, _, errs := f.run("tick", "--dry-run"); code != exitSkipped || holdsOf(t, dir).AwaitingUser {
				t.Errorf("dry run: %d %s", code, errs)
			}
			code, _, errs := f.run("tick")
			if ctl := holdsOf(t, dir); code != exitSkipped || !ctl.AwaitingUser || !strings.Contains(ctl.Note, "cannot be read") || !strings.Contains(errs, "cannot be read") {
				t.Errorf("%d %+v %s", code, ctl, errs)
			}
			if code, out, errs := f.run("stop"); code != exitOK || !holdsOf(t, dir).Stop {
				t.Errorf("%d %s %s", code, out, errs)
			}
		})
	}
}

func TestASecondPauseOnAFrozenRecordSaysTheFreezeIsInPlace(t *testing.T) {
	for name, edit := range map[string]string{"same configuration": "", "edited configuration": "# edited\n"} {
		t.Run(name, func(t *testing.T) {
			f := laneFixture(t)
			dir := filepath.Join(f.dir, "state")
			write(t, filepath.Join(dir, control.FileName), `{"enabled":true,`, 0o600)
			if code, out, errs := f.run("pause"); code != exitOK || !strings.Contains(out, "restrictive freeze persisted") {
				t.Fatal(code, out, errs)
			}
			frozen, _ := os.ReadFile(filepath.Join(dir, control.FileName))
			raw, _ := os.ReadFile(f.cfg)
			write(t, f.cfg, string(raw)+edit, 0o600)
			code, out, errs := f.run("pause")
			if code != exitOK || strings.Contains(errs, "unavailable") || !strings.Contains(out, "restrictive freeze") {
				t.Errorf("%d %s %s", code, out, errs)
			}
			if edit != "" && !strings.Contains(out, "already in place") {
				t.Error(out)
			}
			if after, _ := os.ReadFile(filepath.Join(dir, control.FileName)); string(after) != string(frozen) {
				t.Error("the frozen record changed")
			}
		})
	}
}
