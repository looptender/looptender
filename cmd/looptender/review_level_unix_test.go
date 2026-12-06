//go:build unix

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

// review-level set/clear/show through the command: the loop's own thread
// may raise the level but not lower it; a person may do both; another
// thread may do neither; status shows the level once one is set.
func TestReviewLevelCommand(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	file := filepath.Join(dir, control.ReviewLevelFileName)

	// Default: standard, no status line, JSON says standard and unset.
	if _, text, _ := f.run("status"); strings.Contains(text, "review level") {
		t.Fatalf("status shows a level no one set: %s", text)
	}
	if code, out, errs := f.run("review-level", "show", "--json"); code != exitOK || !strings.Contains(out, `"level":"standard","set":false`) {
		t.Fatalf("show default: %d %s %s", code, out, errs)
	}

	// The loop's own thread raises it.
	t.Setenv("BB_THREAD_ID", "thr_primary")
	if code, out, errs := f.run("review-level", "set", "thorough"); code != exitOK || !strings.Contains(out, "reviews at thorough") {
		t.Fatalf("owner raise: %d %s %s", code, out, errs)
	}
	saved, _ := os.ReadFile(file)
	// ...and cannot lower it, by set or by clear; nothing is written.
	for _, args := range [][]string{{"review-level", "set", "light"}, {"review-level", "set", "standard"}, {"review-level", "clear"}} {
		if code, _, errs := f.run(args...); code != exitFailed || !strings.Contains(errs, "person's action") {
			t.Fatalf("owner %v: %d %s", args, code, errs)
		}
		if now, _ := os.ReadFile(file); string(now) != string(saved) {
			t.Fatalf("owner %v changed the record", args)
		}
	}
	// Another thread cannot even raise it.
	t.Setenv("BB_THREAD_ID", "thr_unrelated")
	if code, _, errs := f.run("review-level", "set", "thorough"); code != exitFailed || !strings.Contains(errs, "only the thread that owns the loop") {
		t.Fatalf("other thread: %d %s", code, errs)
	}

	// An agent that unsets its own identity is still an agent while a
	// same-user ancestor carries one: lowering is refused, nothing written.
	asPerson(t)
	withReviewLevelChain(t, true)
	saved, _ = os.ReadFile(file)
	if code, _, errs := f.run("review-level", "set", "light"); code != exitFailed || !strings.Contains(errs, "person's action") {
		t.Fatalf("agent with cleaned env: %d %s", code, errs)
	}
	if now, _ := os.ReadFile(file); string(now) != string(saved) {
		t.Fatal("agent with cleaned env changed the record")
	}

	// A person lowers it to light; status and its JSON show it.
	withReviewLevelChain(t, false)
	if code, _, errs := f.run("review-level", "set", "light"); code != exitOK {
		t.Fatalf("person lower: %d %s", code, errs)
	}
	if _, text, _ := f.run("status"); !strings.Contains(text, "review level: light (set ") || !strings.Contains(text, " by person)") {
		t.Fatalf("status line: %s", text)
	}
	_, out, _ := f.run("status", "--json")
	var st struct {
		ReviewLevel reviewLevelView `json:"reviewLevel"`
	}
	if json.Unmarshal([]byte(out), &st) != nil || st.ReviewLevel.Level != "light" || !st.ReviewLevel.Set {
		t.Fatalf("status --json: %+v", st.ReviewLevel)
	}

	// Raising from light is open to the owner again; clearing from standard
	// is not lowering.
	t.Setenv("BB_THREAD_ID", "thr_primary")
	if code, _, errs := f.run("review-level", "set", "standard"); code != exitOK {
		t.Fatalf("owner raise to standard: %d %s", code, errs)
	}
	if code, out, errs := f.run("review-level", "clear"); code != exitOK || !strings.Contains(out, "standard again") {
		t.Fatalf("owner clear at standard: %d %s %s", code, out, errs)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("clear left the record: %v", err)
	}

	// An unreadable record counts as thorough: only a person replaces it.
	os.WriteFile(file, []byte("{"), 0o600)
	withReviewLevelChain(t, true)
	if code, _, errs := f.run("review-level", "set", "light"); code != exitFailed || !strings.Contains(errs, "person's action") {
		t.Fatalf("owner over unreadable: %d %s", code, errs)
	}
	if code, out, _ := f.run("review-level", "show"); code != exitOK || !strings.Contains(out, "could not be read") {
		t.Fatalf("show unreadable: %d %s", code, out)
	}

	// Unknown levels are usage errors.
	if code, _, _ := f.run("review-level", "set", "off"); code != exitUsage {
		t.Fatalf("unknown level: %d", code)
	}
}

// withReviewLevelChain gives this process a fixed ancestry: a same-user
// parent that carries a BB thread identity (agent), or a clean same-user
// parent started by another user's process (a person's terminal).
func withReviewLevelChain(t *testing.T, agent bool) {
	t.Helper()
	const root = 0
	me, pid := os.Getuid(), os.Getpid()
	parentEnv := []string{"TERM=xterm"}
	if agent {
		parentEnv = []string{"BB_THREAD_ID=thr_example"}
	}
	procs := fakeProcs{}
	procs[pid] = struct {
		ppid, uid int
		env       []string
		broken    bool
		hidden    bool
	}{pid + 1, me, []string{"PATH=/bin"}, false, false}
	procs[pid+1] = struct {
		ppid, uid int
		env       []string
		broken    bool
		hidden    bool
	}{pid + 2, me, parentEnv, false, false}
	procs[pid+2] = struct {
		ppid, uid int
		env       []string
		broken    bool
		hidden    bool
	}{1, root, nil, false, false}
	old := reviewLevelChain
	reviewLevelChain = procs
	t.Cleanup(func() { reviewLevelChain = old })
}

// The person check reads the ancestry, not only this process's own
// environment: a clean environment under a marked parent is an agent, a
// clean one under another user's process is a person, and a chain that
// cannot be read is an agent.
func TestReviewLevelByPersonReadsAncestry(t *testing.T) {
	asPerson(t)
	withReviewLevelChain(t, true)
	if reviewLevelByPerson() {
		t.Fatal("parent carries BB_THREAD_ID: counted as a person")
	}
	withReviewLevelChain(t, false)
	if !reviewLevelByPerson() {
		t.Fatal("clean chain ending at another user's process: refused")
	}
	reviewLevelChain = fakeProcs{}
	if reviewLevelByPerson() {
		t.Fatal("unreadable chain: counted as a person")
	}
	withReviewLevelChain(t, false)
	t.Setenv("BB_THREAD_ID", "thr_example")
	if reviewLevelByPerson() {
		t.Fatal("own BB_THREAD_ID: counted as a person")
	}
}

// A successor takes standard or thorough; light and an unreadable record
// are not carried, and each is said.
func TestReviewLevelCarry(t *testing.T) {
	pred, next := t.TempDir(), t.TempDir()
	if p := reviewLevelCarryFrom("example-earlier", pred); p != nil {
		t.Fatalf("no record: %+v", p)
	}
	for _, c := range []struct {
		level   control.ReviewLevel
		carried control.ReviewLevel
		say     string
	}{
		{control.ReviewThorough, control.ReviewThorough, "thorough, carried over from loop example-earlier"},
		{control.ReviewStandard, control.ReviewStandard, "standard, carried over"},
		{control.ReviewLight, "", "is at light, which is not carried over"},
	} {
		control.SaveReviewLevel(pred, control.ReviewLevelRecord{Level: c.level, By: "person", SetAt: time.Now().UTC()})
		control.ClearReviewLevel(next)
		p := reviewLevelCarryFrom("example-earlier", pred)
		if p == nil || p.Level != c.carried || !strings.Contains(p.Text, c.say) {
			t.Fatalf("%s: %+v", c.level, p)
		}
		if err := recordReviewLevelCarry(p, next); err != nil {
			t.Fatal(err)
		}
		r, _ := control.LoadReviewLevel(next)
		switch {
		case c.carried == "" && r != nil:
			t.Fatalf("%s carried: %+v", c.level, r)
		case c.carried != "" && (r == nil || r.Level != c.carried || r.By != "setup"):
			t.Fatalf("%s: successor has %+v", c.level, r)
		}
	}
	os.WriteFile(filepath.Join(pred, control.ReviewLevelFileName), []byte("{"), 0o600)
	if p := reviewLevelCarryFrom("example-earlier", pred); p == nil || p.Level != "" || !strings.Contains(p.Text, "could not be read") {
		t.Fatalf("unreadable: %+v", p)
	}
}

// init --succeeds carries thorough to the new loop and says so.
func TestInitSucceedsCarriesReviewLevel(t *testing.T) {
	f := newSetupFixture(t)
	if code, _, errOut := f.run(t, f.args(), ""); code != 0 {
		t.Fatal(errOut)
	}
	pred := filepath.Join(f.destination, config.FileName)
	predCfg, err := config.Load(pred)
	if err != nil {
		t.Fatal(err)
	}
	control.SaveReviewLevel(predCfg.Loop.StateDir, control.ReviewLevelRecord{Level: control.ReviewThorough, By: "person", SetAt: time.Now().UTC()})
	other := filepath.Join(f.root, "other-project")
	os.Mkdir(other, 0o700)
	for _, args := range [][]string{{"init", "-q"}, {"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(f.root, "no-hooks"), "commit", "--allow-empty", "-q", "-m", "test: initialize fictional project"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = other
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Example", "GIT_AUTHOR_EMAIL=example@example.com", "GIT_COMMITTER_NAME=Example", "GIT_COMMITTER_EMAIL=example@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git: %s %v", out, err)
		}
	}
	dest := filepath.Join(f.root, "private", "next")
	code, out, errOut := f.run(t, []string{"--non-interactive", "--name", "example-next", "--agent", "codex", "--project", other, "--directory", dest, "--task", "Continue the fictional example task.", "--succeeds", pred}, "")
	if code != 0 {
		t.Fatal(errOut)
	}
	if !strings.Contains(out, "Review level: thorough, carried over from loop") {
		t.Fatalf("not said:\n%s", out)
	}
	next, err := config.Load(filepath.Join(dest, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if r, err := control.LoadReviewLevel(next.Loop.StateDir); err != nil || r == nil || r.Level != control.ReviewThorough {
		t.Fatalf("successor level: %+v %v", r, err)
	}
}
