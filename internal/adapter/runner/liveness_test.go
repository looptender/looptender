package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/lock"
)

func writeRecord(t *testing.T, rec Record) Dir {
	t.Helper()
	dir := Dir(t.TempDir())
	b, _ := json.Marshal(rec)
	if err := os.WriteFile(filepath.Join(string(dir), "run.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRunningMeansTheTurnLockIsHeldNotThatAPIDExists(t *testing.T) {
	old := time.Now().Add(-21 * 24 * time.Hour)
	phase := func(d Dir) Phase {
		t.Helper()
		st, err := d.Status()
		if err != nil {
			t.Fatal(err)
		}
		return st.Phase
	}
	gone := writeRecord(t, Record{PID: os.Getpid(), StartedAt: old, Argv0: "stand-in", Liveness: livenessLock})
	if got := phase(gone); got != Crashed {
		t.Fatalf("a three-week-old turn whose PID was reused reads as %s", got)
	}
	if got := phase(gone); got != Crashed {
		t.Fatal(got)
	}
	live := writeRecord(t, Record{PID: 0, StartedAt: old, Argv0: "stand-in", Liveness: livenessLock})
	held, err := lock.AcquireNamed(string(live), turnLock)
	if err != nil {
		t.Fatal(err)
	}
	if got := phase(live); got != Running {
		t.Fatalf("a turn whose wrapper holds the lock reads as %s", got)
	}
	if err := os.WriteFile(filepath.Join(string(live), "exit"), []byte("0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := phase(live); got != Running {
		t.Fatal(got)
	}
	if err := os.Remove(filepath.Join(string(live), "exit")); err != nil {
		t.Fatal(err)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	if got := phase(live); got != Crashed {
		t.Fatal(got)
	}
	never := Dir(filepath.Join(t.TempDir(), "never-run"))
	if got := phase(never); got != NeverRun {
		t.Fatal(got)
	}
	if _, err := os.Stat(string(never)); !os.IsNotExist(err) {
		t.Fatal("a status read created the turn directory")
	}
}

func TestLegacyTurnRecordIsStillJudgedByItsPID(t *testing.T) {
	st, err := writeRecord(t, Record{PID: os.Getpid(), StartedAt: time.Now(), Argv0: "stand-in"}).Status()
	if err != nil || st.Phase != Running {
		t.Fatalf("%+v %v", st, err)
	}
	st, err = writeRecord(t, Record{PID: 0, StartedAt: time.Now(), Argv0: "stand-in"}).Status()
	if err != nil || st.Phase != Crashed {
		t.Fatalf("%+v %v", st, err)
	}
}

func TestAReadDuringExitPublicationWaitsForTheCode(t *testing.T) {
	d := writeRecord(t, Record{PID: 0, StartedAt: time.Now(), Argv0: "stand-in", Liveness: livenessLock})
	if err := os.WriteFile(filepath.Join(string(d), finishingName), []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(150 * time.Millisecond)
		os.WriteFile(filepath.Join(string(d), "exit"), []byte("0\n"), 0o600)
	}()
	if st, err := d.Status(); err != nil || st.Phase != Finished || st.ExitCode != 0 {
		t.Fatalf("%+v %v", st, err)
	}
	previous := finishingWait
	finishingWait = 50 * time.Millisecond
	defer func() { finishingWait = previous }()
	dead := writeRecord(t, Record{PID: 0, StartedAt: time.Now(), Argv0: "stand-in", Liveness: livenessLock})
	if err := os.WriteFile(filepath.Join(string(dead), finishingName), []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, err := dead.Status(); err != nil || st.Phase != Crashed {
		t.Fatalf("%+v %v", st, err)
	}
}
