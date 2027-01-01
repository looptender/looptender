//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/daemoninfo"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/state"
)

const (
	rollbackThisBuildEnv = "ROLLBACK_THIS_BUILD"
	rollbackAccount      = "0123456789abcdef0123456789abcdef"
	rollbackHoldNote     = "Fictional hold kept across releases"
)

type handoverWorld struct {
	*fixture
	t        *testing.T
	env      rollbackRelease
	install  string
	stateDir string
}

func thisBuildBinary(t *testing.T) string {
	t.Helper()
	if binary := os.Getenv(rollbackThisBuildEnv); binary != "" {
		return binary
	}
	if os.Getenv(rollbackRequiredEnv) != "" {
		t.Fatalf("%s is required and not set", rollbackThisBuildEnv)
	}
	binary := filepath.Join(t.TempDir(), "looptender")
	if out, err := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags", "-s -w -X main.version=this-build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return binary
}

func handoverInstallDir(t *testing.T) string {
	t.Helper()
	base, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(base, ".rollback-handover-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		t.Fatal(err)
	}
	if refusal := adoptDirsRefusal([]string{dir}); refusal != "" {
		t.Fatalf("a daemon would refuse every build installed here: %s", refusal)
	}
	return dir
}

func newHandoverWorld(t *testing.T, previous, current string) *handoverWorld {
	t.Helper()
	f, release := newRollbackFixture(t, previous)
	w := &handoverWorld{fixture: f, t: t, install: handoverInstallDir(t), stateDir: filepath.Join(f.dir, "state")}
	for label, from := range map[string]string{"previous": previous, "this": current} {
		dir := filepath.Join(w.install, "builds", label)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "looptender"), mustReadFile(t, from), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(w.install, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	launch := filepath.Join(w.install, "bin", "looptender")
	if err := os.Symlink(filepath.Join("..", "current", "looptender"), launch); err != nil {
		t.Fatal(err)
	}
	w.env = rollbackRelease{binary: launch, env: release.env}
	write(t, f.cfg, fmt.Sprintf(`version: 1
loop:
  name: example-handover
  state_dir: state
  adapter: bb
  provider: claude-code
  account: %s
  bb: {thread: thr_primary, cli: %s/bin/bb}
  prompt: Continue the fictional loop.
  network: {check: "off"}
  daemon: {interval: 10s, control_poll: 100ms}
`, rollbackAccount, f.dir), 0o600)
	return w
}

func (w *handoverWorld) link(label string) {
	w.t.Helper()
	tmp := filepath.Join(w.install, "current.tmp")
	if err := os.Symlink(filepath.Join("builds", label), tmp); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(w.install, "current")); err != nil {
		w.t.Fatal(err)
	}
}

func (w *handoverWorld) command(args ...string) {
	w.t.Helper()
	w.commandOf(w.env.binary, args...)
}

func (w *handoverWorld) commandOf(binary string, args ...string) {
	w.t.Helper()
	w.waitFor(strings.Join(args, " "), func() bool {
		code, out := rollbackRelease{binary: binary, env: w.env.env}.run(w.t, w.fixture, args...)
		if code != exitOK && code != exitSkipped {
			w.t.Fatalf("%v exited %d:\n%s", args, code, out)
		}
		return code == exitOK
	})
}

func (w *handoverWorld) start() int {
	w.t.Helper()
	cmd := exec.Command(w.env.binary, "start", "--background", "--json", "-c", w.cfg)
	cmd.Env, cmd.Dir = w.env.env, w.dir
	var errs bytes.Buffer
	cmd.Stderr = &errs
	out, err := cmd.Output()
	var started struct{ PID int }
	if err != nil || json.Unmarshal(out, &started) != nil || started.PID <= 0 {
		w.t.Fatalf("start: %v\n%s%s", err, out, errs.String())
	}
	proc, err := os.FindProcess(started.PID)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() {
		if w.running() {
			_ = proc.Kill()
			w.ended()
		}
	})
	return started.PID
}

func (w *handoverWorld) running() bool {
	held, _ := lock.Held(w.stateDir, lock.Daemon)
	return held
}

func (w *handoverWorld) ended() bool {
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if !w.running() {
			return true
		}
	}
	return false
}

func (w *handoverWorld) shutDown() {
	w.t.Helper()
	w.command("daemon-shutdown")
	if !w.ended() {
		w.t.Fatal("the daemon did not end")
	}
}

func (w *handoverWorld) checks() int {
	b, _ := os.ReadFile(filepath.Join(w.stateDir, state.LogName))
	return strings.Count(string(b), `"event":"tick"`)
}

func (w *handoverWorld) nudge() {
	now := time.Now()
	_ = os.Chtimes(filepath.Join(w.stateDir, control.FileName), now, now)
}

func (w *handoverWorld) waitFor(what string, ok func() bool) {
	w.t.Helper()
	for deadline := time.Now().Add(40 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if ok() {
			return
		}
	}
	runs, _ := os.ReadFile(filepath.Join(w.stateDir, state.LogName))
	record, _ := os.ReadFile(filepath.Join(w.stateDir, adoptRecordName))
	w.t.Fatalf("%s: not reached\nrecord %s\nruns %s", what, record, runs)
}

func (w *handoverWorld) waitForChecks(n int) {
	w.t.Helper()
	before := w.checks()
	w.waitFor(fmt.Sprintf("%d more checks", n), func() bool {
		w.nudge()
		return w.checks() >= before+n
	})
}

func (w *handoverWorld) waitForSwitchDecision() adoptRecord {
	w.t.Helper()
	var record adoptRecord
	w.waitFor("the daemon's decision on the installed build", func() bool {
		w.nudge()
		r, err := loadAdoptRecord(w.stateDir)
		if err != nil || r == nil || r.Outcome == adoptSwitching {
			return false
		}
		record = *r
		return true
	})
	return record
}

func (w *handoverWorld) answering() daemoninfo.Snapshot {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s, err := daemoninfo.Query(ctx, w.stateDir)
	if err != nil {
		w.t.Fatal(err)
	}
	return s
}

func (w *handoverWorld) expectHeld(when, note string) {
	w.t.Helper()
	ctl, err := control.Load(w.stateDir)
	if err != nil || !ctl.AwaitingUser || !strings.Contains(ctl.Note, note) {
		w.t.Fatalf("%s: the loop is not held with %q: %+v %v", when, note, ctl, err)
	}
	if calls := w.read("calls"); strings.Contains(calls, "thread tell") {
		w.t.Fatalf("%s: something was sent:\n%s", when, calls)
	}
}

func TestPreviousReleaseAndThisBuildHandOver(t *testing.T) {
	previous := requireRollbackRelease(t)
	current := thisBuildBinary(t)
	t.Run("upgrade keeps a hold", func(t *testing.T) { handoverUpgrade(t, previous, current) })
	t.Run("a daemon does not move back", func(t *testing.T) { handoverBackRefused(t, previous, current) })
	t.Run("going back from a copy", func(t *testing.T) { handoverBackFromCopy(t, previous, current) })
}

func handoverUpgrade(t *testing.T, previous, current string) {
	w := newHandoverWorld(t, previous, current)
	w.link("previous")
	w.command("enable")
	w.command("await-user", "--note", rollbackHoldNote)
	pid := w.start()
	w.waitForChecks(1)
	w.link("this")
	if r := w.waitForSwitchDecision(); r.Outcome != adoptAdopted || r.From.Label != previousReleaseTag {
		t.Fatalf("the previous release's daemon did not move to this build: %+v", r)
	}
	w.waitForChecks(2)
	if s := w.answering(); s.ProcessID != pid || s.Version == previousReleaseTag {
		t.Fatalf("after the upgrade: %+v, started as %d", s, pid)
	}
	w.expectHeld("after the upgrade", rollbackHoldNote)
}

func handoverBackRefused(t *testing.T, previous, current string) {
	w := newHandoverWorld(t, previous, current)
	accountsDir := providerRestrictionsDir()
	if err := accounts.RecordAccountHold(accountsDir, accounts.AccountHold{Account: rollbackAccount, Provider: "claude-code", RecordedAt: time.Now().Add(-time.Minute), Loop: "example-other", SetBy: accounts.HoldSetBySignal}); err != nil {
		t.Fatal(err)
	}
	holds := filepath.Join(accountsDir, accounts.AccountHoldsFileName)
	recorded := mustReadFile(t, holds)
	w.link("this")
	w.command("enable")
	pid := w.start()
	w.waitFor("the account hold", func() bool {
		ctl, err := control.Load(w.stateDir)
		return err == nil && ctl.AwaitingUser
	})
	version := w.answering().Version
	w.link("previous")
	if r := w.waitForSwitchDecision(); r.Outcome != adoptRefused || r.Reason != adoptStateFormatReason {
		t.Fatalf("a daemon with an account hold did not refuse %s, which ignores the hold: %+v", previousReleaseTag, r)
	}
	w.commandOf(filepath.Join(w.install, "builds", "this", "looptender"), "resume")
	w.waitFor("the account hold after resume", func() bool {
		ctl, err := control.Load(w.stateDir)
		return err == nil && ctl.AwaitingUser
	})
	w.waitForChecks(2)
	w.expectHeld("after resume", "")
	if s := w.answering(); s.ProcessID != pid || s.Version != version {
		t.Fatalf("the daemon changed: %+v, was %s as %d", s, version, pid)
	}
	if got := mustReadFile(t, holds); !bytes.Equal(got, recorded) {
		t.Fatalf("the account hold changed:\n%s\n%s", recorded, got)
	}
}

func handoverBackFromCopy(t *testing.T, previous, current string) {
	w := newHandoverWorld(t, previous, current)
	accountsDir, saved := providerRestrictionsDir(), t.TempDir()
	if err := os.MkdirAll(accountsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	folders := map[string]string{w.stateDir: filepath.Join(saved, "state"), accountsDir: filepath.Join(saved, "accounts")}
	w.link("previous")
	w.command("enable")
	w.command("await-user", "--note", rollbackHoldNote)
	w.start()
	w.waitForChecks(1)
	w.shutDown()
	for from, to := range folders {
		if out, err := exec.Command("cp", "-Rp", from, to).CombinedOutput(); err != nil {
			t.Fatalf("copy: %v\n%s", err, out)
		}
	}

	w.link("this")
	w.start()
	w.waitForChecks(1)
	w.command("resume", "--note", "Fictional resume on the new build")
	w.waitForChecks(1)
	w.shutDown()
	if err := os.Remove(filepath.Join(w.bbDir, "calls")); err != nil {
		t.Fatal(err)
	}

	for folder, copied := range folders {
		if err := os.RemoveAll(folder); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("cp", "-Rp", copied, folder).CombinedOutput(); err != nil {
			t.Fatalf("restore: %v\n%s", err, out)
		}
	}
	w.link("previous")
	w.start()
	w.waitForChecks(2)
	if s := w.answering(); s.Version != previousReleaseTag {
		t.Fatalf("%s is not supervising: %+v", previousReleaseTag, s)
	}
	w.expectHeld("after going back from the copy", rollbackHoldNote)
}
