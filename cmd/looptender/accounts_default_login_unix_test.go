//go:build unix

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/state"
)

func TestStudioPlacesLoopsWhenItsPathHasNoBB(t *testing.T) {
	f := newAccountUseFixture(t, "loop-one", "loop-two")
	program := func(dir string) string {
		p := filepath.Join(f.root, dir, "bb")
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	onPath, inService, recorded := program("path"), program("daemon"), program("recorded")
	stateDir := f.stateDir("loop-one")
	if err := state.Save(stateDir, state.File{BBPath: recorded}); err != nil {
		t.Fatal(err)
	}
	daemonPath := filepath.Join(f.root, "elsewhere") + string(os.PathListSeparator) + "relative" + string(os.PathListSeparator) + filepath.Dir(inService)
	if err := state.SaveBBProgram(stateDir, inService, daemonPath); err != nil {
		t.Fatal(err)
	}
	usedPath := filepath.Join(f.root, "elsewhere") + string(os.PathListSeparator) + filepath.Dir(inService)
	var asked []bbProgram
	prev := bbLoginSettings
	bbLoginSettings = func(refs []bbThreadRef, _ time.Time, _ bool) map[string]accountuse.BBSettings {
		out := map[string]accountuse.BBSettings{}
		for _, r := range refs {
			asked = append(asked, r.program())
			_, err := exec.LookPath(r.CLI)
			out[r.Thread] = accountuse.BBSettings{At: f.now.Add(-time.Minute), Readable: err == nil, Folder: f.workdir}
		}
		return out
	}
	t.Cleanup(func() { bbLoginSettings = prev })

	t.Setenv("PATH", filepath.Dir(onPath))
	cli := placedLoops(collectAccountUse(f.accountsDir, f.regDir, nil, f.now).Accounts)
	if len(cli) != 2 || cli["loop-one"] != "Default observed bb_environment" || !reflect.DeepEqual(asked, []bbProgram{{CLI: "bb"}, {CLI: "bb"}}) {
		t.Fatalf("accounts use placed %v, asked %v", cli, asked)
	}
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	for _, step := range []struct {
		name   string
		change func()
		want   bbProgram
		placed bool
	}{
		{"the program and PATH the loop's supervisor ran", func() {}, bbProgram{CLI: inService, SearchPath: usedPath}, true},
		{"the program the loop's supervisor recorded", func() { _ = os.Remove(filepath.Join(stateDir, state.BBProgramFileName)) }, bbProgram{CLI: recorded}, true},
		{"nothing that can run", func() { _ = os.Chmod(recorded, 0o600) }, bbProgram{CLI: "bb"}, false},
	} {
		step.change()
		asked = nil
		studio := placedLoops(f.dock(true))
		if !reflect.DeepEqual(asked, []bbProgram{step.want, step.want}) {
			t.Fatalf("%s: Studio asked %v", step.name, asked)
		}
		if step.placed && !reflect.DeepEqual(studio, cli) || !step.placed && len(studio) != 0 {
			t.Fatalf("%s: Studio placed %v, accounts use placed %v", step.name, studio, cli)
		}
	}
}
