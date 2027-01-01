package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

func TestAStopHoldsTheLoopAndItsCopyButNotARegisteredOneUntilAResume(t *testing.T) {
	ownWritableHome(t)
	root, err := canonicalFuturePath(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	reg := filepath.Join(root, "registry")
	t.Setenv(registryDirEnv, reg)
	folder := func(path string) string { return filepath.Join(filepath.Dir(path), "state") }
	configure := func(path string) {
		t.Helper()
		text := fmt.Sprintf("version: 1\nloop:\n  name: example-loop\n  adapter: codex\n  codex:\n    workdir: '%s'\n  state_dir: '%s'\n  prompt: Example.\n", filepath.Dir(path), folder(path))
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	project := func(name string) string {
		t.Helper()
		path := filepath.Join(root, name, "looptender.yaml")
		if err := control.Save(folder(path), control.File{Enabled: true}); err != nil {
			t.Fatal(err)
		}
		configure(path)
		return path
	}
	load := func(path string) *config.Config {
		t.Helper()
		cfg, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	held := func(path string) bool {
		t.Helper()
		if err := settleSavedHold(t.Context(), path, load(path)); err != nil {
			t.Fatal(err)
		}
		ctl, err := control.Load(folder(path))
		if err != nil {
			t.Fatal(err)
		}
		return ctl.Stop
	}
	stop := func(path string) {
		t.Helper()
		if _, _, err := saveHoldForLater(path, savedHold{Stop: true, heldLoop: heldLoopAt(path, load(path))}); err != nil {
			t.Fatal(err)
		}
	}
	resume := func(path string) {
		t.Helper()
		var out, errs bytes.Buffer
		if code := run(t.Context(), []string{"resume", "-c", path}, &out, &errs); code != exitOK {
			t.Fatalf("%d %s%s", code, &out, &errs)
		}
	}
	first, separate := project("first"), project("separate")
	if _, err := registry.Add(reg, "example-loop", separate, folder(separate)); err != nil {
		t.Fatal(err)
	}
	stop(first)
	copied := project("copied")
	if !held(first) || !held(copied) || held(separate) {
		t.Fatalf("first %v, copy %v, separate %v", held(first), held(copied), held(separate))
	}
	resume(copied)
	if held(copied) || !held(first) || held(separate) {
		t.Errorf("after the copy's resume: first %v, copy %v, separate %v", held(first), held(copied), held(separate))
	}
	resume(first)
	if held(first) || held(copied) {
		t.Error("held after a resume")
	}
	moved := filepath.Join(root, "moved", "looptender.yaml")
	if err := os.Rename(filepath.Dir(first), filepath.Dir(moved)); err != nil {
		t.Fatal(err)
	}
	configure(moved)
	if held(moved) {
		t.Error("held again after a move on the same disk")
	}
	stop(moved)
	if !held(moved) || !held(copied) || held(separate) {
		t.Error("a later stop does not have its own list")
	}
}
