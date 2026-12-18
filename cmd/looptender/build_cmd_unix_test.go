//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
)

type cliBuildWorld struct {
	*buildWorld
	panelDir string
	now      time.Time
	daemon   daemonStatus
}

func newCLIBuildWorld(t *testing.T) *cliBuildWorld {
	t.Helper()
	w := newBuildWorld(t, "bin")
	cw := &cliBuildWorld{
		buildWorld: w,
		panelDir:   filepath.Join(w.f.dir, "cli-panel"),
		now:        w.t0,
		daemon:     noBuildDaemon,
	}
	asPerson(t)
	withReviewLevelChain(t, false)
	prevChain, prevNow, prevDaemon := buildChain, buildNow, buildInspectDaemon
	buildChain = reviewLevelChain
	buildNow = func() time.Time { return cw.now }
	buildInspectDaemon = func(context.Context, string, string, bool) daemonStatus { return cw.daemon }
	t.Cleanup(func() {
		buildChain, buildNow, buildInspectDaemon = prevChain, prevNow, prevDaemon
	})
	return cw
}

func (cw *cliBuildWorld) runBuild(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(context.Background(), append([]string{"build"}, args...), &out, &errb)
	return code, out.String(), errb.String()
}

func (cw *cliBuildWorld) runJSON(t *testing.T, args ...string) (int, clientReviewReply, string) {
	t.Helper()
	code, out, errs := cw.runBuild(append(args, "--json")...)
	var reply clientReviewReply
	if err := json.Unmarshal([]byte(out), &reply); err != nil {
		t.Fatalf("json decode (%d, %q, %q): %v", code, out, errs, err)
	}
	return code, reply, errs
}

func TestBuildCommandUsageAndFlags(t *testing.T) {
	cw := newCLIBuildWorld(t)
	gitDir := filepath.Join(cw.f.dir, "checkout")
	if err := os.MkdirAll(filepath.Join(gitDir, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		args []string
		want int
	}{
		{"no args", nil, exitUsage},
		{"help", []string{"--help"}, exitOK},
		{"replace help", []string{"replace", "--help"}, exitOK},
		{"undo help", []string{"undo", "--help"}, exitOK},
		{"unknown subcommand", []string{"status", "--loop", cw.entry.Loop}, exitUsage},
		{"missing loop", []string{"replace"}, exitUsage},
		{"extra positional", []string{"replace", "--loop", cw.entry.Loop, "extra"}, exitUsage},
		{"bad expect", []string{"replace", "--loop", cw.entry.Loop, "--expect", "not-a-token"}, exitUsage},
		{"panel dir inside git", []string{"replace", "--loop", cw.entry.Loop, "--panel-directory", filepath.Join(gitDir, "sub")}, exitUsage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, _ := cw.runBuild(tc.args...)
			if code != tc.want {
				t.Fatalf("got %d, want %d", code, tc.want)
			}
		})
	}
}

func TestBuildCommandRefusesAgentAndSupervisedCallers(t *testing.T) {
	cw := newCLIBuildWorld(t)
	origTarget := read(t, cw.target)

	code, preview, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir)
	if code != exitOK || preview.Preview == nil || preview.Preview.Expect == "" {
		t.Fatalf("person preview failed: %d %+v", code, preview)
	}
	expect := preview.Preview.Expect

	for _, marker := range completionMarkers {
		for _, val := range []string{"thr_example123", ""} {
			t.Run(marker+"="+val, func(t *testing.T) {
				asPerson(t)
				withReviewLevelChain(t, false)
				buildChain = reviewLevelChain
				t.Setenv(marker, val)

				for _, args := range [][]string{
					{"replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir},
					{"replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir, "--expect", expect},
					{"undo", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir},
				} {
					c, rep, _ := cw.runJSON(t, args...)
					if c != exitFailed || rep.Preview != nil || rep.Result == nil || rep.Result.Outcome != "refused" || !strings.Contains(rep.Result.Text, "ordinary terminal outside BB") {
						t.Fatalf("args=%v: got %d %+v", args, c, rep)
					}
				}
			})
		}
	}

	t.Run("agent ancestor process", func(t *testing.T) {
		asPerson(t)
		withReviewLevelChain(t, true)
		buildChain = reviewLevelChain
		c, rep, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir, "--expect", expect)
		if c != exitFailed || rep.Result == nil || rep.Result.Outcome != "refused" {
			t.Fatalf("got %d %+v", c, rep)
		}
	})

	t.Run("unreadable process chain", func(t *testing.T) {
		asPerson(t)
		buildChain = fakeProcs{}
		c, rep, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir)
		if c != exitFailed || rep.Result == nil || rep.Result.Outcome != "refused" {
			t.Fatalf("got %d %+v", c, rep)
		}
	})

	if got := read(t, cw.target); got != origTarget {
		t.Fatal("target binary was modified by refused caller")
	}
	if _, err := os.Lstat(cw.panelDir); !os.IsNotExist(err) {
		t.Fatalf("panel directory was created by refused/preview calls: %v", err)
	}
}

func TestBuildCommandPreviewMakesNoWritesAndAppliesReplaceAndUndo(t *testing.T) {
	cw := newCLIBuildWorld(t)
	origTarget := read(t, cw.target)
	wantSource := read(t, cw.source)

	for _, ref := range []string{cw.entry.Loop, cw.entry.ID, dockKey(cw.entry.ID)} {
		code, out, errs := cw.runBuild("replace", "--loop", ref, "--panel-directory", cw.panelDir)
		if code != exitOK || errs != "" || !strings.Contains(out, "To confirm before it expires: looptender build replace --loop "+dockKey(cw.entry.ID)+" --expect r1.") {
			t.Fatalf("ref=%q: code=%d out=%q errs=%q", ref, code, out, errs)
		}
	}
	if _, err := os.Lstat(cw.panelDir); !os.IsNotExist(err) {
		t.Fatalf("preview created panel directory: %v", err)
	}
	if read(t, cw.target) != origTarget {
		t.Fatal("preview modified target")
	}

	code, rep, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir)
	if code != exitOK || rep.Preview == nil || rep.Preview.Action != buildReplaceAction {
		t.Fatalf("preview json: %d %+v", code, rep)
	}
	replaceExpect := rep.Preview.Expect

	cWrongAction, wrongActRep, _ := cw.runJSON(t, "undo", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir, "--expect", replaceExpect)
	if cWrongAction != exitFailed || wrongActRep.Result == nil || wrongActRep.Result.Outcome != "review_again" {
		t.Fatalf("cross-action token accepted: %d %+v", cWrongAction, wrongActRep)
	}

	cw.now = cw.t0.Add(panelHoldFormTTL)
	cExp, expRep, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir, "--expect", replaceExpect)
	if cExp != exitFailed || expRep.Result == nil || expRep.Result.Outcome != "review_again" || expRep.Result.Text != clientReviewExpired {
		t.Fatalf("expired token accepted: %d %+v", cExp, expRep)
	}
	cw.now = cw.t0.Add(time.Second)

	code, applied, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir, "--expect", replaceExpect)
	if code != exitOK || applied.Result == nil || applied.Result.Outcome != "done" {
		t.Fatalf("replace apply: %d %+v", code, applied)
	}
	if got := read(t, cw.target); got != wantSource {
		t.Fatalf("target not replaced: got %q", got)
	}
	if info, err := os.Lstat(cw.target); err != nil || info.Mode().Perm() != 0o750 {
		t.Fatalf("target mode not preserved: %v", err)
	}

	cReplay, replayRep, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir, "--expect", replaceExpect)
	if cReplay != exitFailed || replayRep.Result == nil || replayRep.Result.Outcome != "review_again" {
		t.Fatalf("replayed replace token accepted: %d %+v", cReplay, replayRep)
	}

	cw.now = cw.t0.Add(time.Hour)
	code, undoPrev, _ := cw.runJSON(t, "undo", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir)
	if code != exitOK || undoPrev.Preview == nil || undoPrev.Preview.Action != buildUndoAction {
		t.Fatalf("undo preview: %d %+v", code, undoPrev)
	}
	undoExpect := undoPrev.Preview.Expect

	code, undone, _ := cw.runJSON(t, "undo", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir, "--expect", undoExpect)
	if code != exitOK || undone.Result == nil || undone.Result.Outcome != "done" {
		t.Fatalf("undo apply: %d %+v", code, undone)
	}
	if got := read(t, cw.target); got != origTarget {
		t.Fatalf("undo did not restore exact prior binary: got %q want %q", got, origTarget)
	}

	code, secondUndo, _ := cw.runJSON(t, "undo", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir)
	if code != exitFailed || secondUndo.Result == nil || secondUndo.Result.Outcome != "refused" {
		t.Fatalf("second undo should be refused: %d %+v", code, secondUndo)
	}
}

func TestBuildCommandNegativeControls(t *testing.T) {
	t.Run("responsive daemon refused", func(t *testing.T) {
		cw := newCLIBuildWorld(t)
		cw.daemon = daemonStatus{State: "responsive"}
		code, rep, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir)
		if code != exitFailed || rep.Result == nil || rep.Result.Outcome != "refused" || !strings.Contains(rep.Result.Text, "daemon") {
			t.Fatalf("got %d %+v", code, rep)
		}
	})

	t.Run("held daemon lock refused", func(t *testing.T) {
		cw := newCLIBuildWorld(t)
		code, prev, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir)
		if code != exitOK {
			t.Fatalf("preview: %d %+v", code, prev)
		}
		dl, err := lock.AcquireNamed(cw.entry.StateDir, lock.Daemon)
		if err != nil {
			t.Fatal(err)
		}
		defer dl.Release()
		code, rep, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir, "--expect", prev.Preview.Expect)
		if code != exitFailed || rep.Result == nil || rep.Result.Outcome == "done" {
			t.Fatalf("held daemon lock allowed replace: %d %+v", code, rep)
		}
	})

	t.Run("held tick lock returns skipped", func(t *testing.T) {
		cw := newCLIBuildWorld(t)
		code, prev, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir)
		if code != exitOK {
			t.Fatalf("preview: %d %+v", code, prev)
		}
		tl, err := lock.Acquire(cw.entry.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		defer tl.Release()
		code, rep, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir, "--expect", prev.Preview.Expect)
		if code != exitSkipped || rep.Result == nil || rep.Result.Outcome != "refused" || !rep.Result.Retry {
			t.Fatalf("held tick lock: got %d %+v", code, rep)
		}
	})

	t.Run("recorded managed service refused", func(t *testing.T) {
		cw := newCLIBuildWorld(t)
		plan := servicePlan{
			Backend:    localServiceHost().backend(),
			Label:      "com.example.looptender.test",
			Executable: cw.target,
			Config:     cw.entry.ConfigPath,
			StateDir:   cw.entry.StateDir,
		}
		raw, err := json.Marshal(plan)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cw.entry.StateDir, localServiceHost().recordName()), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		code, rep, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir)
		if code != exitFailed || rep.Result == nil || rep.Result.Outcome != "refused" || !strings.Contains(rep.Result.Text, "service") {
			t.Fatalf("managed service allowed replace: %d %+v", code, rep)
		}
	})

	t.Run("symlink target refused", func(t *testing.T) {
		cw := newCLIBuildWorld(t)
		realBin := filepath.Join(cw.f.dir, "bin", "real-keepgoing")
		if err := os.Rename(cw.target, realBin); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(realBin, cw.target); err != nil {
			t.Fatal(err)
		}
		code, rep, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir)
		if code != exitFailed || rep.Result == nil || rep.Result.Outcome != "refused" || !strings.Contains(rep.Result.Text, "symbolic link") {
			t.Fatalf("symlink allowed replace: %d %+v", code, rep)
		}
	})

	t.Run("target changed between preview and apply refused", func(t *testing.T) {
		cw := newCLIBuildWorld(t)
		code, prev, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir)
		if code != exitOK {
			t.Fatalf("preview: %d %+v", code, prev)
		}
		if err := os.WriteFile(cw.target, []byte("#!/bin/sh\n# tampered after preview\n"), 0o750); err != nil {
			t.Fatal(err)
		}
		code, rep, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir, "--expect", prev.Preview.Expect)
		if code != exitFailed || rep.Result == nil || rep.Result.Outcome != "review_again" {
			t.Fatalf("tampered target allowed replace: %d %+v", code, rep)
		}
	})

	t.Run("undo refuses missing and corrupted backup", func(t *testing.T) {
		cw := newCLIBuildWorld(t)
		code, prev, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir)
		if code != exitOK {
			t.Fatalf("preview: %d %+v", code, prev)
		}
		code, applied, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir, "--expect", prev.Preview.Expect)
		if code != exitOK || applied.Result.Outcome != "done" {
			t.Fatalf("apply: %d %+v", code, applied)
		}
		tmpSession := &buildSession{dir: cw.panelDir}
		u, err := loadBuildUpdate(tmpSession.recordDir(cw.entry))
		if err != nil || u == nil {
			t.Fatalf("loadBuildUpdate: %v %+v", err, u)
		}
		backupBin := filepath.Join(tmpSession.recordDir(cw.entry), buildBackupsDir, u.Backup, buildBackupFile)
		savedBackup, err := os.ReadFile(backupBin)
		if err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(backupBin, []byte("corrupted"), 0o700); err != nil {
			t.Fatal(err)
		}
		code, rep, _ := cw.runJSON(t, "undo", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir)
		if code != exitFailed || rep.Result == nil || rep.Result.Outcome != "refused" || !strings.Contains(rep.Result.Text, "backed-up file") {
			t.Fatalf("corrupted backup allowed undo: %d %+v", code, rep)
		}

		if err := os.Remove(backupBin); err != nil {
			t.Fatal(err)
		}
		code, rep, _ = cw.runJSON(t, "undo", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir)
		if code != exitFailed || rep.Result == nil || rep.Result.Outcome != "refused" || !strings.Contains(rep.Result.Text, "backed-up file") {
			t.Fatalf("missing backup allowed undo: %d %+v", code, rep)
		}

		if err := os.WriteFile(backupBin, savedBackup, 0o700); err != nil {
			t.Fatal(err)
		}
		code, undoPrev, _ := cw.runJSON(t, "undo", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir)
		if code != exitOK || undoPrev.Preview == nil {
			t.Fatalf("undo preview after restoring backup: %d %+v", code, undoPrev)
		}
		if err := os.WriteFile(backupBin, []byte("corrupted-after-preview"), 0o700); err != nil {
			t.Fatal(err)
		}
		code, rep, _ = cw.runJSON(t, "undo", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir, "--expect", undoPrev.Preview.Expect)
		if code != exitFailed || rep.Result == nil || rep.Result.Outcome == "done" {
			t.Fatalf("backup corrupted after preview allowed undo: %d %+v", code, rep)
		}
	})

	t.Run("windows refused", func(t *testing.T) {
		cw := newCLIBuildWorld(t)
		buildOS = "windows"
		code, rep, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir)
		if code != exitFailed || rep.Result == nil || rep.Result.Outcome != "refused" || !strings.Contains(rep.Result.Text, "Windows") {
			t.Fatalf("windows allowed replace: %d %+v", code, rep)
		}
	})

	t.Run("older build without check-executable refused", func(t *testing.T) {
		cw := newCLIBuildWorld(t)
		_ = os.Remove(filepath.Join(cw.entry.StateDir, state.CheckExecutableName))
		code, rep, _ := cw.runJSON(t, "replace", "--loop", cw.entry.Loop, "--panel-directory", cw.panelDir)
		if code != exitFailed || rep.Result == nil || rep.Result.Outcome != "refused" {
			t.Fatalf("missing check-executable allowed replace: %d %+v", code, rep)
		}
	})
}
