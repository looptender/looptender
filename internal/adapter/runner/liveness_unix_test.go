//go:build unix

package runner

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/lock"
)

func TestStartHandsOverToALiveWrapper(t *testing.T) {
	for name, body := range map[string]string{"ends at once": "exit 0", "keeps running": "sleep 30"} {
		t.Run(name, func(t *testing.T) {
			for i := 0; i < 5; i++ {
				d := Dir(t.TempDir())
				if err := d.Start([]string{fakeCLI(t, body)}, string(d), "fictional prompt", nil); err != nil {
					t.Fatal(err)
				}
				st, err := d.Status()
				if err != nil || st.Phase == Crashed || st.Phase == NeverRun || st.Record.Liveness != livenessLock {
					t.Fatalf("right after Start: %+v %v", st, err)
				}
				if name == "ends at once" {
					waitPhase(t, d, Finished)
					continue
				}
				if st.Phase != Running {
					t.Fatalf("a turn that keeps running reads as %s right after Start", st.Phase)
				}
				if err := d.Stop(); err != nil {
					t.Fatal(err)
				}
				waitPhase(t, d, Crashed)
			}
		})
	}
}

func TestKilledWrapperIsCrashedEvenWhenItsPIDIsReused(t *testing.T) {
	d := Dir(t.TempDir())
	if err := d.Start([]string{fakeCLI(t, "sleep 30")}, string(d), "fictional prompt", nil); err != nil {
		t.Fatal(err)
	}
	st := waitPhase(t, d, Running)
	if err := syscall.Kill(-st.Record.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	waitPhase(t, d, Crashed)
	rec := st.Record
	rec.PID = os.Getpid()
	b, _ := json.Marshal(rec)
	if err := os.WriteFile(filepath.Join(string(d), "run.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := d.Status(); err != nil || got.Phase != Crashed {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestBackToBackTurnsNeverReadAsCrashed(t *testing.T) {
	d := Dir(t.TempDir())
	cli := fakeCLI(t, "exit 0")
	for i := 0; i < 40; i++ {
		if err := d.Start([]string{cli}, string(d), "fictional prompt", nil); err != nil {
			t.Fatal(err)
		}
		for {
			st, err := d.Status()
			if err != nil || st.Phase == Crashed || st.Phase == NeverRun {
				t.Fatalf("turn %d: %+v %v", i, st, err)
			}
			if st.Phase == Finished {
				break
			}
		}
	}
}

func TestFinishedTurnHoldsNothingInItsDirectory(t *testing.T) {
	cli := fakeCLI(t, "exit 0")
	for i := 0; i < 20; i++ {
		d := Dir(filepath.Join(t.TempDir(), "target"))
		if err := d.Start([]string{cli}, filepath.Dir(string(d)), "fictional prompt", nil); err != nil {
			t.Fatal(err)
		}
		waitPhase(t, d, Finished)
		held, err := lock.AcquireNamed(string(d), turnLock)
		if err != nil {
			t.Fatalf("turn %d: the lock is still held after the exit code was published: %v", i, err)
		}
		held.Release()
		if err := os.RemoveAll(string(d)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestALateWrapperRunsNothing(t *testing.T) {
	shortStartLimit(t)
	for _, again := range []bool{false, true} {
		d := Dir(t.TempDir())
		log := filepath.Join(t.TempDir(), "runs")
		cli := fakeCLI(t, "echo run >> '"+log+"'")
		declined := filepath.Join(t.TempDir(), "declined")
		if err := d.Start([]string{cli}, string(d), "fictional prompt", []string{"KEEPGOING_TEST_WRAPPER=late", "KEEPGOING_TEST_DECLINED=" + declined}); err == nil {
			t.Fatal("Start returned before the wrapper held the lock")
		}
		want := ""
		if again {
			if err := d.Start([]string{cli}, string(d), "fictional prompt", nil); err != nil {
				t.Fatal(err)
			}
			waitPhase(t, d, Finished)
			want = "run\n"
		}
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if _, err := os.Stat(declined); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("again=%t: the late wrapper never reached its check", again)
			}
		}
		time.Sleep(200 * time.Millisecond)
		if got, _ := os.ReadFile(log); string(got) != want {
			t.Fatalf("again=%t: the agent ran %q, want %q", again, got, want)
		}
		st, err := d.Status()
		if err != nil || (again && st.Phase != Finished) || (!again && (st.Phase != Crashed || !st.Record.Abandoned)) {
			t.Fatalf("again=%t: %+v %v", again, st, err)
		}
	}
}

func TestTheLockIsFreeAsSoonAsTheExitCodeIsVisible(t *testing.T) {
	d := Dir(filepath.Join(t.TempDir(), "target"))
	if err := d.Start([]string{fakeCLI(t, "exit 0")}, filepath.Dir(string(d)), "fictional prompt", []string{"KEEPGOING_TEST_WRAPPER=linger"}); err != nil {
		t.Fatal(err)
	}
	st := waitPhase(t, d, Finished)
	held, err := lock.AcquireNamed(string(d), turnLock)
	if err != nil {
		t.Fatalf("the lock is still held after the exit code was published: %v", err)
	}
	held.Release()
	if !alive(st.Record.PID) {
		t.Fatal("the wrapper had already ended, so this proved nothing")
	}
	if err := os.RemoveAll(string(d)); err != nil {
		t.Fatal(err)
	}
}

func TestConcurrentStartsNeverRunTwoAgentsAtOnce(t *testing.T) {
	for i := 0; i < 5; i++ {
		d := Dir(t.TempDir())
		log := filepath.Join(t.TempDir(), "runs")
		cli := fakeCLI(t, "echo start >> '"+log+"'; sleep 0.3; echo end >> '"+log+"'")
		errs := make(chan error, 2)
		for j := 0; j < 2; j++ {
			go func() { errs <- d.Start([]string{cli}, string(d), "fictional prompt", nil) }()
		}
		started := 0
		for j := 0; j < 2; j++ {
			if <-errs == nil {
				started++
			}
		}
		time.Sleep(time.Second)
		waitPhase(t, d, Finished)
		got, _ := os.ReadFile(log)
		lines := strings.Fields(string(got))
		for k, line := range lines {
			if want := []string{"start", "end"}[k%2]; line != want {
				t.Fatalf("round %d: two agents ran at once: %v", i, lines)
			}
		}
		if runs := len(lines) / 2; started < 1 || runs < started || runs > 2 || len(lines)%2 != 0 {
			t.Fatalf("round %d: %d starts reported success and the agent ran %d times: %v", i, started, runs, lines)
		}
	}
}

func TestStartRefusesWhenThePreviousExitCodeCannotBeRemoved(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop root")
	}
	d := Dir(filepath.Join(t.TempDir(), "target"))
	log := filepath.Join(t.TempDir(), "runs")
	cli := fakeCLI(t, "echo run >> '"+log+"'; echo first; exit 7")
	if err := d.Start([]string{cli}, filepath.Dir(string(d)), "first prompt", nil); err != nil {
		t.Fatal(err)
	}
	first := waitPhase(t, d, Finished)
	before := map[string]string{}
	for _, name := range []string{"run.json", "exit", "stdout", "prompt"} {
		b, err := os.ReadFile(d.path(name))
		if err != nil {
			t.Fatal(err)
		}
		before[name] = string(b)
	}
	if err := os.Chmod(string(d), 0o500); err != nil {
		t.Fatal(err)
	}
	restored := false
	restore := func() {
		if !restored {
			restored = true
			os.Chmod(string(d), 0o700)
		}
	}
	defer restore()
	err := d.Start([]string{cli}, filepath.Dir(string(d)), "second prompt", nil)
	var none notSpawned
	if !errors.As(err, &none) {
		t.Fatalf("Start with an exit code it could not remove returned %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	for name, want := range before {
		if got, _ := os.ReadFile(d.path(name)); string(got) != want {
			t.Errorf("%s changed to %q", name, got)
		}
	}
	if runs, _ := os.ReadFile(log); string(runs) != "run\n" {
		t.Fatalf("the agent ran %q; the refused start must not run it", runs)
	}
	if st, err := d.Status(); err != nil || st.Phase != Finished || st.ExitCode != 7 || st.Record.StopKey != first.Record.StopKey {
		t.Fatalf("the earlier turn reads as %+v %v", st, err)
	}
	restore()
	if err := d.Start([]string{fakeCLI(t, "exit 0")}, filepath.Dir(string(d)), "third prompt", nil); err != nil {
		t.Fatal(err)
	}
	if st := waitPhase(t, d, Finished); st.ExitCode != 0 || st.Record.StopKey == first.Record.StopKey {
		t.Fatalf("%+v", st)
	}
}

func TestStartRefusedPartWayLeavesThePreviousTurnIntact(t *testing.T) {
	d := Dir(filepath.Join(t.TempDir(), "target"))
	if err := d.Start([]string{fakeCLI(t, "echo first; exit 7")}, filepath.Dir(string(d)), "first prompt", nil); err != nil {
		t.Fatal(err)
	}
	first := waitPhase(t, d, Finished)
	if err := os.WriteFile(d.path("stop-request.json"), []byte("earlier request"), 0o600); err != nil {
		t.Fatal(err)
	}
	listing := func() string {
		var b strings.Builder
		entries, _ := os.ReadDir(string(d))
		for _, e := range entries {
			if e.Name() == "turn.lock" {
				continue
			}
			body, _ := os.ReadFile(d.path(e.Name()))
			b.WriteString(e.Name() + "=" + string(body) + ";")
		}
		return b.String()
	}
	before := listing()
	for _, immovable := range []string{"stdout", "stop-request.json", "exit"} {
		renameFile = func(from, to string) error {
			if filepath.Base(from) == immovable {
				return syscall.EPERM
			}
			return os.Rename(from, to)
		}
		err := d.Start([]string{fakeCLI(t, "exit 0")}, filepath.Dir(string(d)), "second prompt", nil)
		renameFile = os.Rename
		var none notSpawned
		if !errors.As(err, &none) {
			t.Fatalf("%s immovable: Start returned %v", immovable, err)
		}
		if after := listing(); after != before {
			t.Fatalf("%s immovable: the previous turn's files changed\n before: %s\n after:  %s", immovable, before, after)
		}
		if st, err := d.Status(); err != nil || st.Phase != Finished || st.ExitCode != 7 || st.Record.StopKey != first.Record.StopKey {
			t.Fatalf("%s immovable: the earlier turn reads as %+v %v", immovable, st, err)
		}
	}
	if err := d.Start([]string{fakeCLI(t, "exit 0")}, filepath.Dir(string(d)), "third prompt", nil); err != nil {
		t.Fatal(err)
	}
	if st := waitPhase(t, d, Finished); st.ExitCode != 0 {
		t.Fatalf("%+v", st)
	}
	entries, _ := os.ReadDir(string(d))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".old") {
			t.Errorf("%s was left behind", e.Name())
		}
	}
}

func TestAStartThatFailsLaterPutsThePreviousTurnBack(t *testing.T) {
	d := Dir(filepath.Join(t.TempDir(), "target"))
	work := filepath.Dir(string(d))
	if err := d.Start([]string{fakeCLI(t, "echo first; exit 7")}, work, "first prompt", nil); err != nil {
		t.Fatal(err)
	}
	first := waitPhase(t, d, Finished)
	contents := func() string {
		var b strings.Builder
		entries, _ := os.ReadDir(string(d))
		for _, e := range entries {
			if e.Name() != "turn.lock" {
				body, _ := os.ReadFile(d.path(e.Name()))
				b.WriteString(e.Name() + "=" + string(body) + ";")
			}
		}
		return b.String()
	}
	before := contents()
	err := d.Start([]string{fakeCLI(t, "exit 0")}, filepath.Join(work, "absent-directory"), "second prompt", nil)
	var none notSpawned
	if !errors.As(err, &none) {
		t.Fatalf("Start in a directory that does not exist returned %v", err)
	}
	if after := contents(); after != before {
		t.Fatalf("the previous turn's files changed\n before: %s\n after:  %s", before, after)
	}
	if st, err := d.Status(); err != nil || st.Phase != Finished || st.ExitCode != 7 || st.Incomplete || string(st.Stdout) != "first\n" || st.Record.StopKey != first.Record.StopKey {
		t.Fatalf("the earlier turn reads as %+v %v", st, err)
	}

	renameFile = func(from, to string) error {
		if filepath.Base(from) == "stdout.old" {
			return syscall.EPERM
		}
		return os.Rename(from, to)
	}
	err = d.Start([]string{fakeCLI(t, "exit 0")}, filepath.Join(work, "absent-directory"), "second prompt", nil)
	renameFile = os.Rename
	if !errors.As(err, &none) || !strings.Contains(err.Error(), "could not all be put back (stdout") || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("Start whose put-back failed returned %v", err)
	}
	if strings.Contains(err.Error(), work) {
		t.Fatalf("the error names a path: %v", err)
	}
	st, err := d.Status()
	if err != nil || st.Phase != Crashed || !st.Incomplete || len(st.Stdout) != 0 {
		t.Fatalf("a turn whose output was not restored reads as %+v %v", st, err)
	}
	if err := d.Start([]string{fakeCLI(t, "exit 0")}, work, "third prompt", nil); err != nil {
		t.Fatal(err)
	}
	if st := waitPhase(t, d, Finished); st.ExitCode != 0 || st.Incomplete {
		t.Fatalf("%+v", st)
	}
	entries, _ := os.ReadDir(string(d))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".old") {
			t.Errorf("%s was left behind", e.Name())
		}
	}
}

func TestFilesAnAgentStillHoldsAreLeftInPlace(t *testing.T) {
	d := Dir(filepath.Join(t.TempDir(), "target"))
	if err := d.Start([]string{fakeCLI(t, "echo first; exit 7")}, filepath.Dir(string(d)), "first prompt", nil); err != nil {
		t.Fatal(err)
	}
	waitPhase(t, d, Finished)
	errInUse := errors.New("fictional: open in another process")
	held := func(names ...string) {
		renameFile = func(from, to string) error {
			for _, n := range names {
				if filepath.Base(from) == n {
					return errInUse
				}
			}
			return os.Rename(from, to)
		}
	}
	fileInUse = func(err error) bool { return errors.Is(err, errInUse) }
	t.Cleanup(func() { renameFile, fileInUse = os.Rename, openElsewhere })

	held("stdout", "stderr", "prompt")
	if err := d.Start([]string{fakeCLI(t, "echo second; exit 0")}, filepath.Dir(string(d)), "second prompt", nil); err != nil {
		t.Fatalf("a start with the output files in use was refused: %v", err)
	}
	renameFile = os.Rename
	if st := waitPhase(t, d, Finished); st.ExitCode != 0 || string(st.Stdout) != "second\n" {
		t.Fatalf("%+v", st)
	}
	for _, name := range []string{"exit", "turn.started"} {
		held(name)
		err := d.Start([]string{fakeCLI(t, "exit 0")}, filepath.Dir(string(d)), "third prompt", nil)
		renameFile = os.Rename
		var none notSpawned
		if !errors.As(err, &none) {
			t.Fatalf("%s in use: Start returned %v", name, err)
		}
		if st, err := d.Status(); err != nil || st.Phase != Finished || st.ExitCode != 0 || string(st.Stdout) != "second\n" {
			t.Fatalf("%s in use: the earlier turn reads as %+v %v", name, st, err)
		}
	}
}
