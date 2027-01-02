//go:build unix

package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func startTurnIgnoringTheStop(t *testing.T, route string) (Dir, string) {
	t.Helper()
	ignoring := filepath.Join(t.TempDir(), "ignoring")
	d, stateDir := startLoopTurn(t, "trap '' TERM; : > '"+ignoring+"'; while :; do sleep 1; done", route)
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Lstat(ignoring); err == nil {
			return d, stateDir
		}
		if time.Now().After(deadline) {
			t.Fatal("the turn never reached the point where it ignores the stop")
		}
	}
}

func startLoopTurn(t *testing.T, script, route string) (Dir, string) {
	t.Helper()
	if home := os.Getenv("HOME"); filepath.Base(home) != "own-home" {
		t.Setenv("HOME", filepath.Join(t.TempDir(), "own-home"))
		t.Setenv("XDG_STATE_HOME", "")
	}
	stateDir := t.TempDir()
	d := Dir(filepath.Join(stateDir, "targets", route))
	if err := d.Start([]string{fakeCLI(t, script)}, stateDir, "fixture", nil); err != nil {
		t.Fatal(err)
	}
	st, err := d.Status()
	if err != nil || st.Phase != Running {
		t.Fatal(st.Phase, err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-st.Record.PID, syscall.SIGKILL) })
	return d, stateDir
}

func runningLoopTurn(t *testing.T, stateDir, route string) LoopTurn {
	t.Helper()
	turn, ok := RunningLoopTurn(stateDir, route)
	if !ok {
		t.Fatal("the running turn is not on record")
	}
	return turn
}

func TestALoopTurnEndsWithItsProcesses(t *testing.T) {
	_, stateDir := startLoopTurn(t, "sleep 60 & sleep 60", "primary")
	turn := runningLoopTurn(t, stateDir, "primary")
	if asked, ended := turn.End(t.Context()); !asked || !ended {
		t.Fatalf("%t %t", asked, ended)
	}
	if !turnProcessesGone(turn.PID) {
		t.Error("processes of the turn are left")
	}
	if _, ok := RunningLoopTurn(stateDir, "primary"); ok {
		t.Error("an ended turn is still reported as running")
	}
}

func TestAnAcknowledgementAloneIsNotAnEndedTurn(t *testing.T) {
	d, stateDir := startTurnIgnoringTheStop(t, "primary")
	turn := runningLoopTurn(t, stateDir, "primary")
	done := make(chan struct{})
	defer func() { <-done }()
	go func() {
		defer close(done)
		for i := 0; i < 100; i++ {
			if m, err := readStopMessage(d.path("stop-request.json")); err == nil {
				_ = writeStopMessage(d.path("stop-ack.json"), m)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	began := time.Now()
	asked, ended := turn.End(t.Context())
	if !asked || ended {
		t.Errorf("%t %t", asked, ended)
	}
	if took := time.Since(began); took > loopTurnEndLimit+2*time.Second {
		t.Errorf("took %s", took)
	}
	if _, err := readStopMessage(d.path("stop-ack.json")); err != nil {
		t.Errorf("no acknowledgement was there: %v", err)
	}
}

func TestAStopRequestStaysInTheFolderTheTurnWasStartedIn(t *testing.T) {
	d, stateDir := startLoopTurn(t, "sleep 60", "primary")
	other, _ := startLoopTurn(t, "sleep 60", "primary")
	turn := runningLoopTurn(t, stateDir, "primary")
	if err := os.Rename(string(d), string(d)+"-aside"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(string(other), string(d)); err != nil {
		t.Fatal(err)
	}
	if asked, ended := turn.End(t.Context()); asked || ended {
		t.Errorf("%t %t", asked, ended)
	}
	if _, err := os.Lstat(other.path("stop-request.json")); !os.IsNotExist(err) {
		t.Errorf("a request reached the other folder: %v", err)
	}
	if _, ok := RunningLoopTurn(stateDir, "primary"); ok {
		t.Error("a linked turn folder is taken for the loop's own")
	}
	if st, _ := other.Status(); st.Phase != Running {
		t.Errorf("the other turn was ended: %s", st.Phase)
	}
}

func TestOnlyTheTurnOnRecordIsTheLoopsRunningTurn(t *testing.T) {
	_, stateDir := startLoopTurn(t, "sleep 60", "earlier")
	for _, route := range []string{"primary", "", ".", "..", "../targets/earlier"} {
		if _, ok := RunningLoopTurn(stateDir, route); ok {
			t.Errorf("route %q has the turn of another route", route)
		}
	}
	runningLoopTurn(t, stateDir, "earlier")
	ForgetLoopTurnExcept(stateDir, "earlier")
	turn := runningLoopTurn(t, stateDir, "earlier")
	_, file, err := loopTurnPath(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	turn.At = time.Unix(0, 0).UTC()
	raw, _ := json.Marshal(turn)
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := RunningLoopTurn(stateDir, "earlier"); ok {
		t.Error("a turn from before the machine started counts as running")
	}
	ForgetLoopTurnExcept(stateDir, "primary")
	if _, err := os.Lstat(file); !os.IsNotExist(err) {
		t.Errorf("the turn of a route the loop left is still on record: %v", err)
	}
}

func TestATurnStartedWithoutARecordIsNotTheLoopsRunningTurn(t *testing.T) {
	d, stateDir := startLoopTurn(t, "sleep 60", "primary")
	_, file, err := loopTurnPath(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if _, ok := RunningLoopTurn(stateDir, "primary"); ok {
		t.Error("a turn with no record is reported")
	}
	if st, _ := d.Status(); st.Phase != Running {
		t.Error("the turn ended")
	}
}
