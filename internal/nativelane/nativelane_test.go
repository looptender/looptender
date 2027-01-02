package nativelane

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/testpath"
)

func TestClassifyNeverTreatsATurnEndAsCompletion(t *testing.T) {
	for _, c := range []struct {
		name                  string
		turn                  Turn
		handoff               Handoff
		state, outcome, class string
	}{
		{"not read", Turn{}, Handoff{Valid: true, Outcome: "complete"}, Running, "", ""},
		{"still running", Turn{Read: true, Running: true}, Handoff{Valid: true, Outcome: "complete"}, Running, "", ""},
		{"clean, handoff complete", Turn{Read: true, Clean: true}, Handoff{Valid: true, Outcome: "complete"}, Settled, "complete", ""},
		{"clean, handoff waiting", Turn{Read: true, Clean: true}, Handoff{Valid: true, Outcome: "waiting"}, Settled, "waiting", ""},
		{"clean, no handoff", Turn{Read: true, Clean: true}, Handoff{}, NoHandoff, "", ""},
		{"error with class", Turn{Read: true, Class: decide.ErrRateLimit}, Handoff{Valid: true, Outcome: "complete"}, Errored, "", string(decide.ErrRateLimit)},
		{"refusal", Turn{Read: true, Class: decide.ErrRefused}, Handoff{Valid: true, Outcome: "complete"}, Errored, "", string(decide.ErrRefused)},
		{"error without class", Turn{Read: true}, Handoff{}, Errored, "", string(decide.ErrUnknown)},
	} {
		s, o, cl := Classify(c.turn, c.handoff)
		if s != c.state || o != c.outcome || cl != c.class {
			t.Errorf("%s: got %s/%s/%s, want %s/%s/%s", c.name, s, o, cl, c.state, c.outcome, c.class)
		}
	}
}

func TestSettleCodexRefusalOverridesCompleteHandoff(t *testing.T) {
	dir := t.TempDir()
	writeLanes(t, dir, Lane{ID: "docs", Route: "primary", Adapter: "codex", State: Running})
	turn := TurnDir(dir, "docs")
	valid := `{"assignment":"docs","assignmentRevision":1,"declaredBy":"docs","declaredAt":"2030-01-02T03:04:05Z","outcome":"complete","availability":"available","blocker":"none","evidenceRefs":["example/evidence.md"],"remainingRefs":[],"dependencyRefs":[],"nextOwner":"coordinator"}`
	for path, body := range map[string]string{
		filepath.Join(turn, "run.json"): "{}",
		filepath.Join(turn, "stdout"):   `{"type":"turn.failed","error":{"code":"cyberPolicy"}}`,
		filepath.Join(turn, "exit"):     "1",
		HandoffPath(dir, "docs"):        valid,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if h := readHandoff(dir, "docs"); !h.Valid || h.Outcome != "complete" {
		t.Fatalf("completion handoff: %+v", h)
	}
	if _, err := Settle(context.Background(), dir, codexResolver, exampleObserved, true); err != nil {
		t.Fatal(err)
	}
	f, _, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if l, ok := f.Find("docs"); !ok || l.State != Errored || l.Outcome != "" || l.ErrorClass != string(decide.ErrRefused) {
		t.Fatalf("persisted lane: %+v", l)
	}
}

func TestLoadRefusesWhatThisBuildCannotRead(t *testing.T) {
	for name, body := range map[string]string{
		"newer version": `{"version":2,"enabled":false,"maxActive":0,"maxPerDay":0,"lanes":[]}`,
		"unknown field": `{"version":1,"enabled":false,"maxActive":0,"maxPerDay":0,"lanes":[],"extra":1}`,
		"bad lane id":   `{"version":1,"enabled":false,"maxActive":0,"maxPerDay":0,"lanes":[{"id":"Bad ID"}]}`,
		"duplicate id":  `{"version":1,"enabled":false,"maxActive":0,"maxPerDay":0,"lanes":[{"id":"a"},{"id":"a"}]}`,
		"not json":      `version: 1`,
	} {
		dir := t.TempDir()
		os.MkdirAll(Dir(dir), 0o700)
		os.WriteFile(filepath.Join(Dir(dir), fileName), []byte(body), 0o600)
		if _, exists, err := Load(dir); !exists || !errors.Is(err, ErrRecord) {
			t.Errorf("%s: exists %v, err %v", name, exists, err)
		}
		if err := Enable(dir, 1, 1, "claude-code"); err == nil {
			t.Errorf("%s: an unreadable record was rewritten", name)
		}
	}
	dir := t.TempDir()
	os.MkdirAll(Dir(dir), 0o700)
	target := filepath.Join(dir, "elsewhere.json")
	os.WriteFile(target, []byte(`{"version":1,"lanes":[]}`), 0o600)
	if err := os.Symlink(target, filepath.Join(Dir(dir), fileName)); err != nil {
		t.Logf("symbolic links unavailable here, case not run: %v", err)
	} else if _, _, err := Load(dir); !errors.Is(err, ErrRecord) {
		t.Errorf("symlink: %v", err)
	}
	if f, exists, err := Load(t.TempDir()); exists || err != nil || f.Version != Version || len(f.Lanes) != 0 {
		t.Errorf("missing record: %+v %v %v", f, exists, err)
	}
}

type fakeSpawn struct {
	gitCalls   [][]string
	gitErr     error
	startErr   error
	started    []config.Agent
	startedDir []string
	prompts    []string
}

func (f *fakeSpawn) deps(now time.Time) Deps {
	return Deps{
		Now: func() time.Time { return now },
		Git: func(_ context.Context, dir string, args ...string) error {
			f.gitCalls = append(f.gitCalls, append([]string{dir}, args...))
			return f.gitErr
		},
		Start: func(_ context.Context, a config.Agent, turnDir, prompt string) error {
			f.started, f.startedDir = append(f.started, a), append(f.startedDir, turnDir)
			f.prompts = append(f.prompts, prompt)
			return f.startErr
		},
	}
}

var exampleRepo = testpath.Abs("/example/repo")

func spawnRequest(t *testing.T, stateDir, id string) Request {
	brief := filepath.Join(t.TempDir(), "brief.md")
	os.WriteFile(brief, []byte("Fictional brief: update the example docs page.\n"), 0o600)
	return Request{StateDir: stateDir, Loop: "example-loop", ID: id, Route: "primary",
		Agent: config.Agent{Adapter: "claude", Claude: &config.Claude{CLI: "/example/bin/claude", Workdir: "/example/elsewhere", Env: map[string]string{"EXAMPLE": "1"}}},
		Repo:  exampleRepo, Base: "origin/main", Branch: "lt/" + id, PromptFile: brief}
}

func TestSpawnNeedsAPersonsOptInAndKeepsTheCaps(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	f := &fakeSpawn{}
	if _, err := Spawn(context.Background(), spawnRequest(t, dir, "docs"), f.deps(now)); !errors.Is(err, ErrDisabled) || len(f.gitCalls) != 0 {
		t.Fatalf("disabled: %v, git %v", err, f.gitCalls)
	}
	if err := Enable(dir, 1, 2, "claude-code"); err != nil {
		t.Fatal(err)
	}
	lane, err := Spawn(context.Background(), spawnRequest(t, dir, "docs"), f.deps(now))
	if err != nil || lane.State != Running {
		t.Fatalf("spawn: %+v %v", lane, err)
	}
	wt := filepath.Join(LaneDir(dir, "docs"), worktreeName)
	want := []string{exampleRepo, "worktree", "add", "-b", "lt/docs", "--", wt, "origin/main"}
	if strings.Join(f.gitCalls[0], " ") != strings.Join(want, " ") {
		t.Fatalf("git %v", f.gitCalls[0])
	}
	c := f.started[0].Claude
	if c.Workdir != wt || c.CLI != "/example/bin/claude" || c.Env["EXAMPLE"] != "1" || c.Env[EnvLaneID] != "docs" || c.Env[EnvHandoff] != HandoffPath(dir, "docs") {
		t.Fatalf("lane agent %+v", c)
	}
	if f.startedDir[0] != TurnDir(dir, "docs") {
		t.Fatalf("turn dir %s", f.startedDir[0])
	}
	if b, _ := os.ReadFile(filepath.Join(LaneDir(dir, "docs"), PromptName)); !strings.HasPrefix(string(b), "Fictional brief") {
		t.Fatalf("prompt copy %q", b)
	}
	if _, err := Spawn(context.Background(), spawnRequest(t, dir, "tests"), f.deps(now)); !errors.Is(err, ErrCap) || len(f.gitCalls) != 1 {
		t.Fatalf("max-active: %v", err)
	}
	if _, err := Spawn(context.Background(), spawnRequest(t, dir, "docs"), f.deps(now)); err == nil {
		t.Fatal("a duplicate lane was spawned")
	}
	settleAll(t, dir)
	if err := Enable(dir, 5, 2, "claude-code"); err != nil {
		t.Fatal(err)
	}
	if _, err := Spawn(context.Background(), spawnRequest(t, dir, "tests"), f.deps(now.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	if _, err := Spawn(context.Background(), spawnRequest(t, dir, "third"), f.deps(now.Add(2*time.Hour))); !errors.Is(err, ErrCap) {
		t.Fatalf("max-per-day: %v", err)
	}
	if _, err := Spawn(context.Background(), spawnRequest(t, dir, "third"), f.deps(now.Add(25*time.Hour))); err != nil {
		t.Fatalf("a day later: %v", err)
	}
}

func settleAll(t *testing.T, dir string) {
	t.Helper()
	if err := update(dir, func(f *File) (bool, error) {
		for i := range f.Lanes {
			f.Lanes[i].State = Settled
		}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAnUnconfirmedStartIsHeldNotRetried(t *testing.T) {
	dir := t.TempDir()
	Enable(dir, 1, 10, "claude-code")
	f := &fakeSpawn{startErr: errors.New("wrapper did not confirm")}
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	if _, err := Spawn(context.Background(), spawnRequest(t, dir, "docs"), f.deps(now)); err == nil {
		t.Fatal("no error for an unconfirmed start")
	}
	rec, _, _ := Load(dir)
	if l, _ := rec.Find("docs"); l.State != Unknown {
		t.Fatalf("state %q", l.State)
	}
	f.startErr = nil
	if _, err := Spawn(context.Background(), spawnRequest(t, dir, "other"), f.deps(now)); !errors.Is(err, ErrCap) {
		t.Fatalf("an unknown lane did not hold its slot: %v", err)
	}
	s, err := Settle(context.Background(), dir, func(string) (config.Agent, bool) { return config.Agent{}, false }, now, true)
	if err != nil || s.Running != 0 || len(s.Unannounced) != 0 {
		t.Fatalf("settle %+v %v", s, err)
	}
	if len(f.started) != 1 {
		t.Fatalf("started %d times", len(f.started))
	}
}

func TestAFailedWorktreeRecordsNothing(t *testing.T) {
	dir := t.TempDir()
	Enable(dir, 1, 10, "claude-code")
	f := &fakeSpawn{gitErr: errors.New("fatal: invalid reference")}
	if _, err := Spawn(context.Background(), spawnRequest(t, dir, "docs"), f.deps(time.Now())); err == nil {
		t.Fatal("no error")
	}
	rec, _, _ := Load(dir)
	if len(rec.Lanes) != 0 || len(f.started) != 0 {
		t.Fatalf("recorded %+v, started %d", rec.Lanes, len(f.started))
	}
	if _, err := os.Stat(LaneDir(dir, "docs")); !os.IsNotExist(err) {
		t.Fatalf("lane directory left: %v", err)
	}
}

func TestNoticeSentAnnouncesOrCountsAnAttempt(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	update(dir, func(f *File) (bool, error) {
		f.Lanes = []Lane{{ID: "a", State: Settled, Outcome: "complete"}, {ID: "b", State: NoHandoff}, {ID: "c", State: Running}}
		return true, nil
	})
	if err := NoticeSent(dir, []string{"a", "b"}, errors.New("rejected"), now); err != nil {
		t.Fatal(err)
	}
	rec, _, _ := Load(dir)
	if s := summarize(rec); len(s.Unannounced) != 2 || s.NoticeAttempts != 1 || s.Running != 1 {
		t.Fatalf("%+v", s)
	}
	NoticeSent(dir, []string{"a"}, nil, now)
	rec, _, _ = Load(dir)
	if s := summarize(rec); len(s.Unannounced) != 1 || s.Unannounced[0].ID != "b" {
		t.Fatalf("%+v", s)
	}
	line := NoticeLine(Lane{ID: "a", State: Settled, Outcome: "complete"}, "/example/loop.yaml", "")
	if line != "Looptender lane a: settled, outcome complete. Details: looptender lanes show -c /example/loop.yaml a" {
		t.Fatalf("%q", line)
	}
}

func TestSpawnPromptText(t *testing.T) {
	dir := t.TempDir()
	if err := Enable(dir, 2, 5, "claude-code"); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	var startedPrompt string
	deps := Deps{
		Now: func() time.Time { return now },
		Git: func(_ context.Context, _ string, args ...string) error {
			return os.MkdirAll(args[5], 0o700)
		},
		Start: func(_ context.Context, _ config.Agent, _, prompt string) error {
			startedPrompt = prompt
			return nil
		},
	}
	agent := config.Agent{Adapter: "claude", Claude: &config.Claude{Model: "claude-sonnet-5-5"}}
	lane, err := Spawn(context.Background(), Request{
		StateDir: dir, Loop: "example", ID: "inline-brief", Route: "primary", Agent: agent,
		Repo: exampleRepo, Base: "origin/main", Branch: "cb/inline", PromptText: "Fictional inline brief.\n",
	}, deps)
	if err != nil {
		t.Fatalf("spawn with PromptText: %v", err)
	}
	if lane.State != Running || startedPrompt != "Fictional inline brief.\n"+HandoffInstructions("inline-brief") {
		t.Fatalf("unexpected lane=%+v prompt=%q", lane, startedPrompt)
	}
	if _, err := Spawn(context.Background(), Request{
		StateDir: dir, Loop: "example", ID: "both-prompts", Route: "primary", Agent: agent,
		Repo: exampleRepo, Base: "origin/main", Branch: "cb/both", PromptFile: "/example/p.md", PromptText: "both",
	}, deps); err == nil {
		t.Fatal("expected error when both PromptFile and PromptText are set")
	}
}
