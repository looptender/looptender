//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/session"
)

func acpFolderLoop(t *testing.T, root, work, name string) (string, string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(dir, "state")
	path := filepath.Join(dir, "looptender.yaml")
	write(t, path, "version: 1\nloop:\n  name: "+name+"\n  state_dir: "+stateDir+"\n  adapter: acp\n  acp: {command: [absent-"+name+"], workdir: "+work+"}\n  prompt: Fictional task.\n", 0o600)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, cfg.Loop.StateDir
}

func TestACPLoopsThatRanInOneFolderAreNotHeldByTheirSharedClaim(t *testing.T) {
	f := newFixture(t)
	work := filepath.Join(f.dir, "acp-work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	first, firstState := acpFolderLoop(t, f.dir, work, "example-acp-one")
	second, secondState := acpFolderLoop(t, f.dir, work, "example-acp-two")
	for path, dir := range map[string]string{first: firstState, second: secondState} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := control.Save(dir, control.File{Enabled: true}); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		noteSupervisor(cfg)
	}
	for _, path := range []string{first, second} {
		if code, _, errs := runWith("enable", "-c", path); code != exitOK || !strings.Contains(errs, "never at the same moment") {
			t.Fatalf("a loop that was on: %d %s", code, errs)
		}
	}
	third, _ := acpFolderLoop(t, f.dir, work, "example-acp-three")
	if code, _, errs := runWith("enable", "-c", third); code != exitFailed || !strings.Contains(errs, "--allow-second-loop") {
		t.Fatalf("a new loop beside them: %d %s", code, errs)
	}
}

func TestAnACPLoopRunsWhenTheOtherLoopInItsFolderIsGone(t *testing.T) {
	f := newFixture(t)
	work := filepath.Join(f.dir, "acp-work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	gone, _ := acpFolderLoop(t, f.dir, work, "example-acp-gone")
	if code, _, errs := runWith("enable", "-c", gone); code != exitOK {
		t.Fatalf("first: %d %s", code, errs)
	}
	cfg, err := config.Load(gone)
	if err != nil {
		t.Fatal(err)
	}
	noteSupervisor(cfg)
	if err := os.RemoveAll(filepath.Dir(gone)); err != nil {
		t.Fatal(err)
	}
	left, _ := acpFolderLoop(t, f.dir, work, "example-acp-left")
	if code, _, errs := runWith("enable", "-c", left); code != exitOK || strings.Contains(errs, "example-acp-gone") {
		t.Fatalf("the loop that is left: %d %s", code, errs)
	}
	dir, _, err := session.Dir(true)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := session.Of(config.Agent{Adapter: "acp", ACP: &config.ACPConfig{Workdir: work}})
	claim, err := session.Take(dir, id, session.Holder{Loop: "example-acp-left", PID: os.Getpid()})
	if err != nil {
		t.Fatal(err)
	}
	claim.Release()
}
