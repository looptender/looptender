package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

func TestInitRegistersALoopForAnExistingBBThreadSoBBRecognisesIt(t *testing.T) {
	setupCortexInitTestEnv(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	regDir := filepath.Join(root, "registry")
	t.Setenv(registryDirEnv, regDir)
	repo := filepath.Join(root, "workspace", "example-app")
	makeCortexTestRepo(t, repo)

	initLoop := func(name string, extra ...string) (int, string) {
		args := append([]string{"init", "--non-interactive", "--name", name, "--agent", "bb", "--thread", "thr_example_" + strings.ReplaceAll(name, "-", "_"), "--provider", "codex",
			"--project", repo, "--directory", filepath.Join(root, "loops", name), "--task", "Fictional task.", "--no-memory-dir"}, extra...)
		code, _, errOut := runCLIForCortexInitTest(args...)
		return code, errOut
	}
	names := func() []string {
		f, err := registry.Load(regDir)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range f.Entries {
			out = append(out, e.Loop)
		}
		return out
	}

	if code, errOut := initLoop("loop-dry", "--dry-run"); code != exitOK {
		t.Fatalf("dry run failed (%d): %s", code, errOut)
	}
	if got := names(); len(got) != 0 {
		t.Fatalf("a dry run registered %v", got)
	}
	if code, errOut := initLoop("loop-text"); code != exitOK || strings.Contains(errOut, "not registered") {
		t.Fatalf("init failed (%d): %s", code, errOut)
	}
	if code, errOut := initLoop("loop-json", "--json"); code != exitOK {
		t.Fatalf("init --json failed (%d): %s", code, errOut)
	}
	if got := names(); strings.Join(got, ",") != "loop-text,loop-json" {
		t.Fatalf("registered %v, want both created BB thread loops", got)
	}
	f, _ := registry.Load(regDir)
	for _, e := range f.Entries {
		c, err := control.Load(e.StateDir)
		if err != nil || c.Enabled {
			t.Fatalf("registering at init must not enable %s: %+v (%v)", e.Loop, c, err)
		}
	}
}
