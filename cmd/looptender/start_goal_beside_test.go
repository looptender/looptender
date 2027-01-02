package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

type besideFixture struct {
	goalFixture
	beside string
	cfg    *config.Config
	at     time.Time
	turn   int
}

func newBesideFixture(t *testing.T, name string) *besideFixture {
	t.Helper()
	if !progressBesideSupported {
		t.Skip("macOS and Linux only")
	}
	f := &besideFixture{goalFixture: newGoalFixture(t, name), at: progressTestNow}
	f.beside = filepath.Join(f.project, "plan.progress.md")
	return f
}

func (f *besideFixture) started(t *testing.T) string {
	t.Helper()
	code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project, progressBeside: true}, "yes\n")
	if code != exitOK || strings.Contains(errOut, "beside the goal") {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	f.cfg = cfg
	return out
}

func (f *besideFixture) check(t *testing.T) string {
	t.Helper()
	f.turn++
	f.at = f.at.Add(5 * time.Minute)
	res := supervise.Result{State: "active", Action: "wake"}
	if f.turn%2 == 0 {
		res = supervise.Result{State: "idle", Action: "none"}
	}
	refreshProgressFile(f.cfg, res, nil, f.at)
	rec := loadProgressRecord(f.cfg.Loop.StateDir)
	if rec == nil || rec.Beside == nil {
		t.Fatalf("record: %+v", rec)
	}
	return rec.Beside.Problem
}

func (f *besideFixture) text(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(f.beside)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (f *besideFixture) git(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(f.root, "no-hooks"), "-c", "user.name=Example Person", "-c", "user.email=person@example.com"}, args...)...)
	cmd.Dir = f.project
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s %v", args, out, err)
	}
}

func TestStartGoalWritesProgressBesideTheGoalOnlyWhenAsked(t *testing.T) {
	f := newBesideFixture(t, "example-goal-beside")
	gitBefore, err := state.Fingerprint([]string{f.project})
	if err != nil {
		t.Fatal(err)
	}
	out := f.started(t)
	if !strings.Contains(out, f.beside+"\n  A shorter text beside the goal file, changed only when the loop's state changes.") {
		t.Fatal(out)
	}
	first := f.text(t)
	rec := loadProgressRecord(f.cfg.Loop.StateDir)
	if rec == nil || rec.Beside == nil || rec.Beside.Path != f.beside || !rec.Beside.created() || rec.Beside.Problem != "" || len(rec.Beside.Mark) != 16 {
		t.Fatalf("record: %+v", rec)
	}
	start := progressBesideStart("example-goal-beside", rec.Beside.Mark)
	if !strings.HasPrefix(first, start) || !strings.Contains(first, "Goal file: plan.txt\n") || !strings.Contains(first, "Status: NOT STARTED.") {
		t.Fatal(first)
	}
	if strings.Contains(first, f.root) || strings.Contains(first, "Last checked") || strings.Contains(first, "is not running") || !strings.Contains(first, "looptender status -c \"$HOME/") {
		t.Fatalf("a personal path or a per-check time:\n%s", first)
	}
	if info, err := os.Lstat(f.beside); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", info, err)
	}
	if b, _ := os.ReadFile(f.goal); string(b) != goalFixtureText {
		t.Fatalf("the goal file changed: %q", b)
	}
	before, _ := os.ReadDir(f.project)
	if problem := f.check(t); problem != "" {
		t.Fatal(problem)
	}
	working := f.text(t)
	if working == first || !strings.Contains(working, "The agent is working. Looptender woke the agent.") || !strings.HasPrefix(working, start) {
		t.Fatal(working)
	}
	refreshProgressFile(f.cfg, supervise.Result{State: "active", Action: "wake"}, nil, f.at.Add(time.Hour))
	if again := f.text(t); again != working {
		t.Fatalf("a check that saw nothing new changed the file:\n%s", again)
	}
	if after, _ := os.ReadDir(f.project); len(after) != len(before) {
		t.Fatalf("the project holds %v, had %v", after, before)
	}
	if gitAfter, err := state.Fingerprint([]string{f.project}); err != nil || !state.SameProgress(gitBefore, gitAfter) {
		t.Fatalf("the untracked progress file counts as a change in Git: %v\n%s\n%s", err, gitBefore, gitAfter)
	}
	if code, _, errOut := f.start(t, startGoalOptions{project: f.project, progressBeside: true}, ""); code != exitUsage || !strings.Contains(errOut, "chosen only when a loop is first set up") {
		t.Fatalf("%d %s", code, errOut)
	}
	if err := os.Remove(f.beside); err != nil {
		t.Fatal(err)
	}
	if problem := f.check(t); problem != besideNotFound {
		t.Fatal(problem)
	}
	if _, err := os.Lstat(f.beside); !os.IsNotExist(err) {
		t.Fatalf("a deleted progress file came back: %v", err)
	}
}

func TestProgressBesideRefreshesOnlyTheFileLooptenderMade(t *testing.T) {
	f := newBesideFixture(t, "example-goal-owned")
	f.started(t)
	if problem := f.check(t); problem != "" {
		t.Fatal(problem)
	}
	kept := f.text(t)
	start := progressBesideStart("example-goal-owned", loadProgressRecord(f.cfg.Loop.StateDir).Beside.Mark)
	unmarked := progressBesideStart("example-goal-owned", "")

	moved := f.project + "-moved"
	if err := os.Rename(f.project, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, f.project); err != nil {
		t.Fatal(err)
	}
	if problem := f.check(t); problem != besideLink {
		t.Fatal(problem)
	}
	if got, _ := os.ReadFile(filepath.Join(moved, "plan.progress.md")); string(got) != kept {
		t.Fatalf("a refresh followed a link to the folder:\n%s", got)
	}
	if line := progressBesideStatus(f.cfg).line(); !strings.Contains(line, "is not written: it is reached through a link") {
		t.Fatal(line)
	}
	var shown, errOut bytes.Buffer
	_ = status(env{ctx: context.Background(), stdout: &shown, stderr: &errOut}, f.cfg, f.at, false, time.Hour)
	if !strings.Contains(shown.String(), "progress:  "+f.beside+" (beside the goal file) is not written: it is reached through a link") {
		t.Fatalf("%s\n%s", shown.String(), errOut.String())
	}
	if err := os.Remove(f.project); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(moved, f.project); err != nil {
		t.Fatal(err)
	}
	if problem := f.check(t); problem != "" {
		t.Fatal(problem)
	}

	if err := os.WriteFile(f.beside, []byte("My own fictional notes.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if problem := f.check(t); problem != besideLinesChanged || f.text(t) != "My own fictional notes.\n" {
		t.Fatalf("%s\n%s", problem, f.text(t))
	}
	otherID := progressBesideStart("example-goal-owned", "ffeeddccbbaa9988") + "\nMy own fictional notes.\n"
	for _, own := range []string{unmarked + "\nMy own fictional notes.\n", otherID} {
		if err := os.WriteFile(f.beside, []byte(own), 0o600); err != nil {
			t.Fatal(err)
		}
		if problem := f.check(t); problem != besideLinesChanged || f.text(t) != own {
			t.Fatalf("a file on the same inode without the recorded file id: %s\n%s", problem, f.text(t))
		}
	}
	if err := os.Truncate(f.beside, 0); err != nil {
		t.Fatal(err)
	}
	if problem := f.check(t); problem != besideLinesChanged || f.text(t) != "" {
		t.Fatalf("a file a person emptied was written: %s\n%s", problem, f.text(t))
	}
	if err := os.WriteFile(f.beside, []byte(start), 0o600); err != nil {
		t.Fatal(err)
	}
	if problem := f.check(t); problem != "" || !strings.HasPrefix(f.text(t), start) || f.text(t) == start {
		t.Fatalf("the file with its two lines back was not written again: %s\n%s", problem, f.text(t))
	}

	own := progressFilePath(f.cfgPath)
	ownText, err := os.ReadFile(own)
	if err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(t.TempDir(), "elsewhere.md")
	if err := os.WriteFile(elsewhere, ownText, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(own); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, own); err != nil {
		t.Fatal(err)
	}
	was := f.text(t)
	if problem := f.check(t); problem != "" || f.text(t) == was {
		t.Fatalf("a problem with looptender's own-folder file stopped the one beside the goal: %s", problem)
	}
	if b, _ := os.ReadFile(elsewhere); !bytes.Equal(b, ownText) {
		t.Fatal("the own-folder file was written through a link")
	}
	if err := os.Remove(own); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		if err := os.Chmod(f.cfg.Loop.StateDir, 0o500); err != nil {
			t.Fatal(err)
		}
		was := f.text(t)
		f.at = f.at.Add(5 * time.Minute)
		unsaved := refreshProgressFile(f.cfg, supervise.Result{State: "error", Action: "reprompt"}, nil, f.at)
		again := refreshProgressFile(f.cfg, supervise.Result{State: "error", Action: "reprompt"}, nil, f.at.Add(5*time.Minute))
		if err := os.Chmod(f.cfg.Loop.StateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if unsaved == nil || f.text(t) == was || !strings.Contains(f.text(t), "ended with an error") {
			t.Fatalf("a record that could not be saved: %v\n%s", unsaved, f.text(t))
		}
		if again == nil || !strings.Contains(progressUnsavedLine, "Each check says this") {
			t.Fatalf("the next check did not report the unsaved record again: %v", again)
		}
	}
	if os.Geteuid() != 0 {
		if err := os.Chmod(f.beside, 0o400); err != nil {
			t.Fatal(err)
		}
		was := f.text(t)
		if problem := f.check(t); problem != besideNotWritable || f.text(t) != was {
			t.Fatalf("%s\n%s", problem, f.text(t))
		}
		if err := os.Chmod(f.beside, 0o600); err != nil {
			t.Fatal(err)
		}
		if problem := f.check(t); problem != "" || f.text(t) == was {
			t.Fatalf("%s\n%s", problem, f.text(t))
		}
	}

	secret := filepath.Join(t.TempDir(), "private-notes.txt")
	replaced := []string{besideAnotherFile, besideLinesChanged}
	for _, c := range []struct {
		name     string
		plant    func() error
		problems []string
	}{
		{"a person's own file", func() error { return os.WriteFile(f.beside, []byte("My own fictional notes.\n"), 0o600) }, replaced},
		{"a person's own file with looptender's two lines and no file id", func() error { return os.WriteFile(f.beside, []byte(unmarked+"\nMy own fictional notes.\n"), 0o600) }, replaced},
		{"a link", func() error { return os.Symlink(secret, f.beside) }, []string{besideLink}},
		{"a second name for another file", func() error { return os.Link(secret, f.beside) }, []string{besideAnotherFile, besideNotPlain}},
		{"a folder", func() error { return os.Mkdir(f.beside, 0o700) }, []string{besideNotPlain}},
	} {
		if err := os.WriteFile(secret, []byte(start+"fictional private text\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(f.beside); err != nil {
			t.Fatal(err)
		}
		if err := c.plant(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		was, _ := os.ReadFile(f.beside)
		if problem := f.check(t); !slices.Contains(c.problems, problem) {
			t.Errorf("%s: recorded %q", c.name, problem)
		}
		if is, _ := os.ReadFile(f.beside); !bytes.Equal(was, is) {
			t.Errorf("%s was overwritten:\n%s", c.name, is)
		}
		if b, _ := os.ReadFile(secret); !strings.Contains(string(b), "fictional private text") {
			t.Errorf("%s: a file outside the project was overwritten", c.name)
		}
	}
	if b, _ := os.ReadFile(f.goal); string(b) != goalFixtureText {
		t.Fatalf("the goal file changed: %q", b)
	}
}

func TestStartGoalLeavesAnExistingFileBesideTheGoalAlone(t *testing.T) {
	f := newBesideFixture(t, "example-goal-kept")
	if err := os.WriteFile(f.beside, []byte("My own fictional notes.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project, progressBeside: true}, "yes\n")
	review, _, _ := strings.Cut(out, "Type yes")
	if code != exitOK || !strings.Contains(review, f.beside+"\n  "+startGoalBesideTaken) || strings.Contains(errOut, "beside") || !strings.Contains(out, progressFilePath(f.cfgPath)) {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if rec := loadProgressRecord(cfg.Loop.StateDir); rec == nil || rec.Beside != nil {
		t.Fatalf("record: %+v", rec)
	}
	refreshProgressFile(cfg, supervise.Result{State: "active", Action: "wake"}, nil, progressTestNow)
	if b, _ := os.ReadFile(f.beside); string(b) != "My own fictional notes.\n" {
		t.Fatalf("overwritten: %q", b)
	}
	if progressBesideExcept(cfg, false) != nil {
		t.Fatal("a file looptender did not make is left out of the Git reading")
	}
}

func TestStartGoalWritesNothingBesideTheGoalByDefault(t *testing.T) {
	f := newGoalFixture(t, "example-goal-plain")
	if code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "yes\n"); code != exitOK || strings.Contains(out, "beside the goal file") {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	if _, err := os.Lstat(filepath.Join(f.project, "plan.progress.md")); !os.IsNotExist(err) {
		t.Fatalf("a file was written beside the goal: %v", err)
	}
}

func TestStartGoalRefusesProgressBesideAGoalThatIsALink(t *testing.T) {
	f := newBesideFixture(t, "example-goal-linked")
	link := filepath.Join(f.root, "plan-link.txt")
	if err := os.Symlink(f.goal, link); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := f.start(t, startGoalOptions{goal: link, agent: "codex", project: f.project, progressBeside: true}, "yes\n")
	if code != exitUsage || !strings.Contains(errOut, "is a link to another file, and --progress-beside follows no link") || !strings.Contains(errOut, "Nothing changed") {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	f.wroteNothing(t)
	for _, name := range []string{f.beside, filepath.Join(f.root, "plan-link.progress.md")} {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			t.Fatalf("%s was written: %v", name, err)
		}
	}
}

func TestProgressBesideCreatesNothingWithoutItsRecord(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a folder cannot be closed to writing for this user")
	}
	f := newBesideFixture(t, "example-goal-unrecorded")
	if code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "yes\n"); code != exitOK {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(cfg.Loop.StateDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cfg.Loop.StateDir, 0o700) })
	before, _ := os.ReadDir(f.project)
	if path, err := startProgressBeside(cfg, progressTestNow); err == nil || path != f.beside {
		t.Fatalf("%s %v", path, err)
	}
	if after, _ := os.ReadDir(f.project); len(after) != len(before) {
		t.Fatalf("the project holds %v, had %v", after, before)
	}
	if rec := loadProgressRecord(cfg.Loop.StateDir); rec == nil || rec.Beside != nil {
		t.Fatalf("record: %+v", rec)
	}
}

func TestProgressBesideNotCreatedThroughALinkedFolder(t *testing.T) {
	f := newBesideFixture(t, "example-goal-swapped")
	if code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "yes\n"); code != exitOK {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	moved := f.project + "-moved"
	if err := os.Rename(f.project, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, f.project); err != nil {
		t.Fatal(err)
	}
	if _, err := startProgressBeside(cfg, progressTestNow); err != errProgressBesideLink {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(moved, "plan.progress.md")); !os.IsNotExist(err) {
		t.Fatalf("created through a link: %v", err)
	}
	rec := loadProgressRecord(cfg.Loop.StateDir)
	if rec == nil || rec.Beside == nil || rec.Beside.Problem != besideNotCreated || rec.Beside.created() {
		t.Fatalf("record: %+v", rec)
	}
	if line := progressBesideStatus(cfg).line(); !strings.Contains(line, "it was not created") {
		t.Fatal(line)
	}
}

func TestProgressBesideCommittedCopyIsNoProgress(t *testing.T) {
	f := newBesideFixture(t, "example-goal-tracked")
	f.started(t)
	page := filepath.Join(f.project, "page.txt")
	if err := os.WriteFile(page, []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.git(t, "add", "plan.progress.md", "page.txt")
	f.git(t, "commit", "-q", "-m", "test: add a fictional page and the progress file")
	repos := []string{f.project}
	opts := tickOptions(env{ctx: context.Background(), stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}, f.cfg, false)
	if opts.ReadProgress == nil {
		t.Fatal("a check reads Git without leaving the progress file out")
	}
	read := func() string {
		t.Helper()
		r, err := opts.ReadProgress(repos, state.ReadPlan{})
		if err != nil || len(r.Unread) > 0 {
			t.Fatalf("%v %+v", err, r.Unread)
		}
		return r.Fingerprint
	}
	clean, plain := read(), ""
	if plain, err := state.Fingerprint(repos); err != nil || !state.SameProgress(clean, plain) {
		t.Fatalf("%v\n%s\n%s", err, clean, plain)
	}
	was := f.text(t)
	if problem := f.check(t); problem != "" || f.text(t) == was {
		t.Fatalf("%s\n%s", problem, f.text(t))
	}
	if refreshed := read(); !state.SameProgress(clean, refreshed) {
		t.Fatalf("looptender's own refresh of a committed progress file counts as progress:\n%s\n%s", clean, refreshed)
	}
	plain, err := state.Fingerprint(repos)
	if err != nil || state.SameProgress(clean, plain) {
		t.Fatalf("the reading without the exception did not see the refresh: %v", err)
	}
	f.git(t, "add", "plan.progress.md")
	if staged := read(); !state.SameProgress(clean, staged) {
		t.Fatalf("a staged progress file counts as progress:\n%s\n%s", clean, staged)
	}
	if err := os.WriteFile(page, []byte("hello, fictional world\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed := read(); state.SameProgress(clean, changed) {
		t.Fatal("a change to another tracked file is no longer progress")
	}
	other := filepath.Join(f.project, "notes", "plan.progress.md")
	if err := os.MkdirAll(filepath.Dir(other), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("fictional\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.git(t, "add", "notes/plan.progress.md")
	f.git(t, "commit", "-q", "-m", "test: add a file of the same name elsewhere", "--", "notes/plan.progress.md")
	base := read()
	if err := os.WriteFile(other, []byte("fictional, changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed := read(); state.SameProgress(base, changed) {
		t.Fatal("a file of the same name in another folder was left out too")
	}
}

func TestProgressRecordSavedShape(t *testing.T) {
	at := time.Date(2027, 1, 2, 9, 30, 0, 0, time.UTC)
	rec := progressRecord{Version: 1, Loop: "example-loop", Path: "/example/loops/example-loop/progress.md", GoalFile: "/example/project/plan.txt", CreatedAt: at, MessageDiffered: true,
		Beside: &progressBeside{Path: "/example/project/plan.progress.md", Device: 7, Inode: 9, Mark: "0011223344556677", Empty: true, Problem: besideNotFound},
		Checks: []progressCheck{{At: at, State: "active", Action: "wake", Failed: true}}}
	got, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"version":1,"loop":"example-loop","path":"/example/loops/example-loop/progress.md","goalFile":"/example/project/plan.txt","createdAt":"2027-01-02T09:30:00Z","messageDiffered":true,"beside":{"path":"/example/project/plan.progress.md","device":7,"inode":9,"mark":"0011223344556677","empty":true,"problem":"not_found"},"checks":[{"at":"2027-01-02T09:30:00Z","state":"active","action":"wake","failed":true}]}`
	if string(got) != want {
		t.Fatalf("the saved shape of %s changed; update docs/design/saved-state-policy.md with it:\n%s", progressRecordName, got)
	}
	plain, _ := json.Marshal(progressRecord{Version: 1, Loop: "example-loop", Path: "/example/loops/example-loop/progress.md", GoalFile: "/example/project/plan.txt", CreatedAt: at})
	if want := `{"version":1,"loop":"example-loop","path":"/example/loops/example-loop/progress.md","goalFile":"/example/project/plan.txt","createdAt":"2027-01-02T09:30:00Z"}`; string(plain) != want {
		t.Fatalf("%s", plain)
	}
}

func (f *besideFixture) plainStart(t *testing.T) {
	t.Helper()
	if code, out, errOut := f.start(t, startGoalOptions{agent: "codex", project: f.project}, "yes\n"); code != exitOK {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	f.cfg = cfg
}

func TestProgressBesideAfterAWriteThatFailed(t *testing.T) {
	f := newBesideFixture(t, "example-goal-unwritten")
	f.plainStart(t)
	old := progressBesideWrite
	t.Cleanup(func() { progressBesideWrite = old })
	progressBesideWrite = func(*os.File, []byte) (int, error) { return 0, errors.New("fictional write failure") }
	path, err := startProgressBeside(f.cfg, progressTestNow)
	progressBesideWrite = old
	if err == nil || path != f.beside || f.text(t) != "" {
		t.Fatalf("%s %v %q", path, err, f.text(t))
	}
	rec := loadProgressRecord(f.cfg.Loop.StateDir)
	if rec == nil || rec.Beside == nil || !rec.Beside.created() || !rec.Beside.Empty || rec.Beside.Problem != besideNotWritable {
		t.Fatalf("record: %+v", rec.Beside)
	}
	if line := progressBesideStatus(f.cfg).line(); !strings.Contains(line, "it cannot be written") {
		t.Fatal(line)
	}
	if progressBesideExcept(f.cfg, false) != nil {
		t.Fatal("a file that is not being written is left out of the Git reading")
	}
	if problem := f.check(t); problem != "" || !strings.HasPrefix(f.text(t), progressBesideStart("example-goal-unwritten", rec.Beside.Mark)) {
		t.Fatalf("%s\n%s", problem, f.text(t))
	}
	if rec := loadProgressRecord(f.cfg.Loop.StateDir); rec.Beside.Empty {
		t.Fatal("the record still says the file is empty")
	}
	if err := os.Truncate(f.beside, 0); err != nil {
		t.Fatal(err)
	}
	if problem := f.check(t); problem != besideLinesChanged || f.text(t) != "" {
		t.Fatalf("an emptied file was written again without the record saying it was empty: %s", problem)
	}
}

func TestProgressBesideAfterARecordThatCouldNotBeSaved(t *testing.T) {
	f := newBesideFixture(t, "example-goal-unnamed")
	f.plainStart(t)
	old, saves := progressRecordSave, 0
	t.Cleanup(func() { progressRecordSave = old })
	progressRecordSave = func(dir string, rec progressRecord) error {
		if saves++; saves == 2 {
			return errors.New("fictional save failure")
		}
		return old(dir, rec)
	}
	path, err := startProgressBeside(f.cfg, progressTestNow)
	progressRecordSave = old
	if err != errProgressBesideUnnamed || path != f.beside {
		t.Fatalf("%s %v", path, err)
	}
	made := f.text(t)
	if !strings.HasPrefix(made, "Progress of example-goal-unnamed\n") {
		t.Fatal(made)
	}
	rec := loadProgressRecord(f.cfg.Loop.StateDir)
	if rec == nil || rec.Beside == nil || rec.Beside.created() || rec.Beside.Problem != besideNotCreated {
		t.Fatalf("record: %+v", rec.Beside)
	}
	if problem := f.check(t); problem != besideNotCreated || f.text(t) != made {
		t.Fatalf("%s\n%s", problem, f.text(t))
	}
	if progressBesideExcept(f.cfg, false) != nil {
		t.Fatal("a file the record does not name is left out of the Git reading")
	}
}

func TestProgressBesideLeftOutOnlyWhileItIsLooptendersFile(t *testing.T) {
	f := newBesideFixture(t, "example-goal-replaced")
	f.started(t)
	f.git(t, "add", "plan.progress.md")
	f.git(t, "commit", "-q", "-m", "test: add the progress file")
	repos := []string{f.project}
	read := func() string {
		t.Helper()
		opts := tickOptions(env{ctx: context.Background(), stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}, f.cfg, false)
		plan := opts.ReadProgress
		if plan == nil {
			plan = func(repositories []string, p state.ReadPlan) (state.ProgressRead, error) {
				return state.ReadProgress(context.Background(), repositories, p)
			}
		}
		r, err := plan(repos, state.ReadPlan{})
		if err != nil || len(r.Unread) > 0 {
			t.Fatalf("%v %+v", err, r.Unread)
		}
		return r.Fingerprint
	}
	clean := read()
	mark := loadProgressRecord(f.cfg.Loop.StateDir).Beside.Mark
	if err := os.WriteFile(f.beside, []byte(progressBesideStart("example-goal-replaced", "")+"\nMy own fictional notes.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed := read(); state.SameProgress(clean, changed) {
		t.Fatal("a file without the recorded file id was left out of the Git reading")
	}
	if err := os.WriteFile(f.beside, []byte(progressBesideStart("example-goal-replaced", mark)+"\nfictional\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if own := read(); !state.SameProgress(clean, own) {
		t.Fatal("looptender's own file was not left out")
	}
	if err := os.Chmod(f.beside, 0o400); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		if problem := f.check(t); problem != besideNotWritable {
			t.Fatal(problem)
		}
		if progressBesideExcept(f.cfg, false) != nil {
			t.Fatal("a file looptender no longer writes is still left out")
		}
		if changed := read(); state.SameProgress(clean, changed) {
			t.Fatal("a file looptender no longer writes is still left out of the Git reading")
		}
	}
	if err := os.Remove(f.beside); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(f.beside, 0o700); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(f.beside, "work.txt")
	if err := os.WriteFile(work, []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.git(t, "add", "-A", "plan.progress.md")
	f.git(t, "commit", "-q", "-m", "test: a folder takes the name")
	base := read()
	if err := os.WriteFile(work, []byte("two, changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed := read(); state.SameProgress(base, changed) {
		t.Fatal("a folder that took the name hid the files under it")
	}
}

func TestProgressBesideLeftOutWhateverTheLetterCase(t *testing.T) {
	f := newBesideFixture(t, "example-goal-cased")
	notes := filepath.Join(f.project, "notes")
	if err := os.Mkdir(notes, 0o700); err != nil {
		t.Fatal(err)
	}
	typed := filepath.Join(f.project, "NOTES")
	if _, err := os.Stat(typed); err != nil {
		t.Skip("this filesystem tells letter case apart")
	}
	if err := os.WriteFile(filepath.Join(notes, "plan.txt"), []byte(goalFixtureText), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := f.start(t, startGoalOptions{goal: filepath.Join(typed, "plan.txt"), agent: "codex", project: f.project, progressBeside: true}, "yes\n")
	if code != exitOK || strings.Contains(errOut, "beside the goal") {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	f.cfg, f.beside = cfg, filepath.Join(notes, "plan.progress.md")
	f.git(t, "add", "notes/plan.progress.md")
	f.git(t, "commit", "-q", "-m", "test: add the progress file")
	read := tickOptions(env{ctx: context.Background(), stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}, f.cfg, false).ReadProgress
	if read == nil {
		t.Fatal("a check reads Git without leaving the progress file out")
	}
	clean, err := read([]string{f.project}, state.ReadPlan{})
	if err != nil {
		t.Fatal(err)
	}
	was := f.text(t)
	if problem := f.check(t); problem != "" || f.text(t) == was {
		t.Fatalf("%s\n%s", problem, f.text(t))
	}
	refreshed, err := read([]string{f.project}, state.ReadPlan{})
	if err != nil || !state.SameProgress(clean.Fingerprint, refreshed.Fingerprint) {
		t.Fatalf("a path typed in another letter case is not left out: %v\n%s\n%s", err, clean.Fingerprint, refreshed.Fingerprint)
	}
}

func TestProgressBesideDryRunCheckSavesNothing(t *testing.T) {
	f := newBesideFixture(t, "example-goal-dry")
	f.started(t)
	rec := loadProgressRecord(f.cfg.Loop.StateDir)
	rec.Beside.Problem = besideManyNames
	if err := saveProgressRecord(f.cfg.Loop.StateDir, *rec); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(progressRecordPath(f.cfg.Loop.StateDir))
	if err != nil {
		t.Fatal(err)
	}
	read := func(dryRun bool) {
		t.Helper()
		opts := tickOptions(env{ctx: context.Background(), stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}, f.cfg, dryRun)
		if opts.ReadProgress == nil {
			t.Fatal("the check reads Git without leaving the progress file out")
		}
		if _, err := opts.ReadProgress([]string{f.project}, state.ReadPlan{}); err != nil {
			t.Fatal(err)
		}
	}
	read(true)
	if now, _ := os.ReadFile(progressRecordPath(f.cfg.Loop.StateDir)); !bytes.Equal(now, saved) {
		t.Fatalf("a dry-run check wrote the progress record:\n%s", now)
	}
	read(false)
	if rec := loadProgressRecord(f.cfg.Loop.StateDir); rec == nil || rec.Beside.Problem != "" {
		t.Fatalf("a real check did not clear the reason: %+v", rec.Beside)
	}
}
