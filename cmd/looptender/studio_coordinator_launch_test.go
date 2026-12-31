package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/gitexec"
	"github.com/looptender/looptender/internal/loopmsg"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/projectnames"
	"github.com/looptender/looptender/internal/state"
)

type coordinatorLaunchTest struct {
	*studioWorkTestEnv
	project  string
	mu       sync.Mutex
	gitArgs  [][]string
	starts   []string
	startCtx []bool
	startOut int
	telegram bool

	models    []bbModel
	modelsErr error
}

func newCoordinatorLaunchTest(t *testing.T) *coordinatorLaunchTest {
	t.Helper()
	env := newStudioWorkTestEnv(t, "claude-opus-5-5", "high", 2, 6)
	x := &coordinatorLaunchTest{studioWorkTestEnv: env, project: filepath.Join(env.root, "example-app")}
	t.Setenv("LOOPTENDER_CORTEX_ROOT", filepath.Join(env.root, "cortex", "projects"))
	for _, name := range completionMarkers {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(x.project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(x.project, "package.json"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	x.git(t, "init", "-q", "-b", "main")
	x.git(t, "add", "package.json")
	x.git(t, "commit", "-q", "-m", "test: initialize fictional project")
	if err := state.SaveDisplayName(env.entry.StateDir, "Example API · Coordinator (Claude Code)", state.DisplayNameSet, env.now); err != nil {
		t.Fatal(err)
	}
	oldDigests := agreementDigestDir
	t.Cleanup(func() { agreementDigestDir = oldDigests })
	agreementDigestDir = func() (string, error) { return filepath.Join(env.root, "agreement-digests"), nil }
	oldNames := projectNamesDir
	t.Cleanup(func() { projectNamesDir = oldNames })
	projectNamesDir = func() (string, error) { return filepath.Join(env.root, "project-names"), nil }
	oldGit, oldTelegram, oldStart, oldLook, oldInit := studioCoordinatorGit, studioCoordinatorTelegram, studioCoordinatorStart, studioCoordinatorLookPath, studioCoordinatorInit
	t.Cleanup(func() {
		studioCoordinatorGit, studioCoordinatorTelegram, studioCoordinatorStart, studioCoordinatorLookPath, studioCoordinatorInit = oldGit, oldTelegram, oldStart, oldLook, oldInit
	})
	realGit := studioCoordinatorGit
	studioCoordinatorGit = func(ctx context.Context, repo string, args ...string) (string, error) {
		x.mu.Lock()
		x.gitArgs = append(x.gitArgs, append([]string{repo}, args...))
		x.mu.Unlock()
		return realGit(ctx, repo, args...)
	}
	realViewGit := studioCoordinatorViewGit
	t.Cleanup(func() { studioCoordinatorViewGit = realViewGit })
	studioCoordinatorViewGit = func(ctx context.Context, view *gitexec.View, repo string, args ...string) (string, error) {
		x.mu.Lock()
		x.gitArgs = append(x.gitArgs, append([]string{repo}, args...))
		x.mu.Unlock()
		return realViewGit(ctx, view, repo, args...)
	}
	studioCoordinatorTelegram = func() bool { return x.telegram }
	oldModels := studioCoordinatorListModels
	t.Cleanup(func() { studioCoordinatorListModels = oldModels })
	studioCoordinatorListModels = func(context.Context) ([]bbModel, error) { return x.models, x.modelsErr }
	studioCoordinatorStart = func(ctx context.Context, cfgPath string) (int, string) {
		x.mu.Lock()
		defer x.mu.Unlock()
		x.starts = append(x.starts, cfgPath)
		x.startCtx = append(x.startCtx, studioCoordinatorLaunchRun(ctx))
		if x.startOut != exitOK {
			return x.startOut, "start: the daemon did not acknowledge startup"
		}
		return exitOK, ""
	}
	studioCoordinatorLookPath = func(name string) (string, error) { return filepath.Join(env.root, "bin", name), nil }
	return x
}

func (x *coordinatorLaunchTest) git(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", x.project, "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(x.root, "no-hooks")}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Example", "GIT_AUTHOR_EMAIL=example@example.com", "GIT_COMMITTER_NAME=Example", "GIT_COMMITTER_EMAIL=example@example.com", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (x *coordinatorLaunchTest) request() studioCoordinatorPrepareRequest {
	return studioCoordinatorPrepareRequest{Project: x.project, Lanes: true, TalksTo: []string{x.parentKey}, Report: "off"}
}

func (x *coordinatorLaunchTest) prepare(t *testing.T, req studioCoordinatorPrepareRequest) studioCoordinatorReply {
	t.Helper()
	w := x.post(studioCoordinatorPrepare, req, x.formToken(), x.session)
	if w.Code != http.StatusOK {
		t.Fatalf("prepare: %d %s", w.Code, w.Body.String())
	}
	var rep studioCoordinatorReply
	if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	return rep
}

func (x *coordinatorLaunchTest) confirm(t *testing.T, form string) studioCoordinatorReply {
	t.Helper()
	w := x.post(studioCoordinatorConfirm, studioCoordinatorConfirmRequest{Action: studioCoordinatorAction}, form, x.session)
	if w.Code != http.StatusOK {
		t.Fatalf("confirm: %d %s", w.Code, w.Body.String())
	}
	var rep studioCoordinatorReply
	if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	return rep
}

func (x *coordinatorLaunchTest) launches(t *testing.T) coordinatorLaunchesRecord {
	t.Helper()
	dir, err := coordinatorLaunchesDir()
	if err != nil {
		t.Fatal(err)
	}
	rec, err := readCoordinatorLaunches(dir)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func (x *coordinatorLaunchTest) pairs(t *testing.T) loopmsg.Pairs {
	t.Helper()
	dir, err := loopmsg.Dir()
	if err != nil {
		t.Fatal(err)
	}
	pairs, err := loopmsg.LoadPairs(dir)
	if err != nil {
		t.Fatal(err)
	}
	return pairs
}

func (x *coordinatorLaunchTest) fetched() bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, a := range x.gitArgs {
		if slices.Contains(a, "fetch") || slices.Contains(a, "pull") {
			return true
		}
	}
	return false
}

func coordinatorPreviewText(p *studioCoordinatorPreview) string {
	var b strings.Builder
	for _, l := range p.Lines {
		for _, part := range l {
			b.WriteString(part.T)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func TestStudioCoordinatorLaunchHappyPath(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	x.telegram = true
	req := x.request()
	req.Report = "telegram"
	req.Goal = "Ship the fictional example."
	head := x.git(t, "rev-parse", "HEAD")
	rep := x.prepare(t, req)
	if rep.Preview == nil {
		t.Fatalf("no preview: %+v", rep.Result)
	}
	p := rep.Preview
	text := coordinatorPreviewText(p)
	for _, want := range []string{"Example App · Coordinator (Claude Code)", "with no fetch", head[:12], "Lanes: on", "idle with fewer than 2 working, it is told once that lane slots are free", "Lane network: Looptender adds no limit.", "lanes can reach any network address, and may reach the local services of your user on this computer, including this account's stored logins and Looptender's own router.", "Example API · Coordinator (Claude Code) (messages, both ways)", "Reports: to the Telegram chat", "1 of 6", "node", "accept edits"} {
		if !strings.Contains(text, want) && !strings.Contains(p.Name, want) {
			t.Errorf("review lacks %q:\n%s", want, text)
		}
	}
	if p.BaseCommit != head || p.Base != "main" || p.Agreement != "standard" || p.Report != "telegram" {
		t.Fatalf("preview %+v", p)
	}
	for _, want := range []string{"You are the coordinator for Example App", "looptender status -c", "Start no lanes and no project work until it is", "looptender lanes spawn", "Example API · Coordinator (Claude Code)", "Preset: Standard", "Goal: Ship the fictional example."} {
		if !strings.Contains(p.FirstMessage, want) {
			t.Errorf("first message lacks %q:\n%s", want, p.FirstMessage)
		}
	}
	res := x.confirm(t, p.Form)
	if res.Result == nil || res.Result.Outcome != "done" {
		t.Fatalf("confirm: %+v", res.Result)
	}
	if len(x.starts) != 1 || !x.startCtx[0] || x.starts[0] != filepath.Join(filepath.Dir(p.Writable[2]), config.FileName) {
		t.Fatalf("starts %v ctx %v", x.starts, x.startCtx)
	}
	cfg, err := config.Load(x.starts[0])
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Loop.Name != p.Loop || cfg.Loop.Claude.Workdir != p.Worktree || cfg.Loop.Report == nil || cfg.Loop.Report.Format != "telegram" || cfg.Loop.Limits.MaxSends != 120 {
		t.Fatalf("config %+v", cfg.Loop)
	}
	if cfg.Loop.Progress.LaneSlots != 2 {
		t.Fatalf("lane slots %d", cfg.Loop.Progress.LaneSlots)
	}
	if !slices.Equal(cfg.Loop.Progress.Repositories, []string{x.project}) {
		t.Fatalf("repositories %v", cfg.Loop.Progress.Repositories)
	}
	if got := x.git(t, "-C", p.Worktree, "rev-parse", "HEAD"); got != head {
		t.Fatalf("worktree at %s, want %s", got, head)
	}
	if branch := x.git(t, "-C", p.Worktree, "branch", "--show-current"); branch != "" {
		t.Fatalf("worktree is on branch %q, not detached", branch)
	}
	prompt, err := os.ReadFile(filepath.Join(filepath.Dir(x.starts[0]), "prompt.md"))
	if err != nil || !strings.Contains(string(prompt), p.FirstMessage) {
		t.Fatalf("prompt %v:\n%s", err, prompt)
	}
	lf, _, err := nativelane.Load(cfg.Loop.StateDir)
	if err != nil || !lf.Enabled || lf.MaxActive != 2 || lf.MaxPerDay != 6 {
		t.Fatalf("lanes %+v %v", lf, err)
	}
	dir, err := loopmsg.Dir()
	if err != nil {
		t.Fatal(err)
	}
	self, peer := loopmsg.LoopOf(cfg.Loop.StateDir, cfg.Loop.Name), loopmsg.LoopOf(x.entry.StateDir, x.entry.Loop)
	pairs, err := loopmsg.LoadPairs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !pairs.Allowed(self.Key, peer.Key) || !pairs.Allowed(peer.Key, self.Key) || len(pairs.Pairs) != 2 {
		t.Fatalf("pairs %+v", pairs)
	}
	for _, name := range []string{"MEMORY.md", "PROJECT.md"} {
		if _, err := os.Stat(filepath.Join(p.Writable[1], name)); err != nil {
			t.Fatalf("Cortex file %s: %v", name, err)
		}
	}
	show := agreementShow(filepath.Dir(p.Writable[1]), "example-app")
	if show.Agreement == nil || show.Agreement.AnsweredFrom != "studio" || show.Agreement.Goal != "Ship the fictional example." {
		t.Fatalf("agreement %+v", show)
	}
	wake, err := composeWakeForTest(cfg.Loop)
	if err != nil || wake.Text != p.FirstMessage || wake.Agreement == "" || strings.Count(wake.Text, "Preset: Standard") != 1 {
		t.Fatalf("the first wake repeats or loses the agreement: %+v %v", wake, err)
	}
	rec := x.launches(t)
	if len(rec.Entries) != 1 || rec.Entries[0].Outcome != coordinatorLaunchDone || rec.Entries[0].Loop != p.Loop || rec.Entries[0].Digest == "" {
		t.Fatalf("launch record %+v", rec)
	}
	var steps []string
	for _, s := range rec.Entries[0].Steps {
		steps = append(steps, s.Step+":"+s.Outcome)
	}
	if want := []string{"cortex:done", "home:done", "worktree:done", "init:done", "agreement:done", "profile:done", "registry:done", "lanes:done", "messages:done", "start:done"}; !slices.Equal(steps, want) {
		t.Fatalf("steps %v", steps)
	}
	if x.fetched() {
		t.Fatalf("the launch fetched: %v", x.gitArgs)
	}
	if again := x.confirm(t, p.Form); again.Result == nil || again.Result.Outcome != "review_again" || len(x.starts) != 1 {
		t.Fatalf("a second confirm of one review: %+v", again.Result)
	}
}

func TestStudioCoordinatorLaunchWithoutLanesTalkOrReports(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	req := studioCoordinatorPrepareRequest{Project: x.project, Agreement: "local", Toolchains: []string{}}
	rep := x.prepare(t, req)
	if rep.Preview == nil {
		t.Fatalf("no preview: %+v", rep.Result)
	}
	text := coordinatorPreviewText(rep.Preview)
	for _, want := range []string{"Lanes: off.", "Talks to: no other coordinator.", "Reports: off."} {
		if !strings.Contains(text, want) {
			t.Errorf("review lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Lane network") {
		t.Fatalf("a review without lanes describes their network:\n%s", text)
	}
	if strings.Contains(text, "node") || !strings.Contains(rep.Preview.FirstMessage, "Lanes are off for this loop") {
		t.Fatalf("review %s\n%s", text, rep.Preview.FirstMessage)
	}
	res := x.confirm(t, rep.Preview.Form)
	if res.Result == nil || res.Result.Outcome != "done" {
		t.Fatalf("confirm: %+v", res.Result)
	}
	cfg, err := config.Load(x.starts[0])
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Loop.Report != nil {
		t.Fatalf("a report block was written: %+v", cfg.Loop.Report)
	}
	if cfg.Loop.Progress.LaneSlots != 0 {
		t.Fatalf("lane slots were written with lanes off: %d", cfg.Loop.Progress.LaneSlots)
	}
	if lf, _, err := nativelane.Load(cfg.Loop.StateDir); err == nil && lf.Enabled {
		t.Fatalf("lanes were turned on: %+v", lf)
	}
	allowed := extraArgValues(cfg.Loop.Claude.ExtraArgs, "--allowedTools")
	if len(allowed) != 1 || strings.Contains(allowed[0], "node") || strings.Contains(allowed[0], "npm") {
		t.Fatalf("allowed %v", allowed)
	}
}

func TestStudioCoordinatorPrepareRefusals(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	plain := filepath.Join(x.root, "plain-folder")
	if err := os.MkdirAll(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(x.root, "empty-repo")
	if err := os.MkdirAll(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", empty, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	for _, tc := range []struct {
		name  string
		edit  func(*studioCoordinatorPrepareRequest)
		field string
		text  string
	}{
		{"relative path", func(r *studioCoordinatorPrepareRequest) { r.Project = "example-app" }, "project", "full path"},
		{"not a checkout", func(r *studioCoordinatorPrepareRequest) { r.Project = plain }, "project", "not a Git checkout"},
		{"no commit", func(r *studioCoordinatorPrepareRequest) { r.Project = empty }, "project", "no commit"},
		{"subfolder", func(r *studioCoordinatorPrepareRequest) { r.Project = filepath.Join(x.project, ".git") }, "project", ""},
		{"unknown route", func(r *studioCoordinatorPrepareRequest) { r.Route = "no-such-route" }, "route", "not in the standard route list"},
		{"hands-off", func(r *studioCoordinatorPrepareRequest) { r.Agreement = "hands-off" }, "agreement", "Hands-off is not offered"},
		{"telegram not set up", func(r *studioCoordinatorPrepareRequest) { r.Report = "telegram" }, "report", "not set up"},
		{"other report", func(r *studioCoordinatorPrepareRequest) { r.Report = "webhook" }, "report", ""},
		{"unknown peer", func(r *studioCoordinatorPrepareRequest) { r.TalksTo = []string{"lzzzzzzzzzzzz"} }, "talksTo", ""},
		{"unknown toolchain", func(r *studioCoordinatorPrepareRequest) { r.Toolchains = []string{"ruby"} }, "toolchains", ""},
		{"toolchain not in the root files", func(r *studioCoordinatorPrepareRequest) { r.Toolchains = []string{"node", "go"} }, "toolchains", "presence check"},
		{"two-line goal", func(r *studioCoordinatorPrepareRequest) { r.Goal = "one\ntwo" }, "goal", "one line"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := x.request()
			tc.edit(&req)
			rep := x.prepare(t, req)
			if rep.Preview != nil || rep.Result == nil || rep.Result.Outcome != "refused" || rep.Result.Field != tc.field || !strings.Contains(rep.Result.Text, tc.text) {
				t.Fatalf("got %+v", rep.Result)
			}
		})
	}
	if len(x.starts) != 0 || len(x.launches(t).Entries) != 0 {
		t.Fatal("a refused review started or counted something")
	}
}

func TestStudioCoordinatorSecondCoordinatorNeedsASlice(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	first := x.prepare(t, x.request())
	if res := x.confirm(t, first.Preview.Form); res.Result == nil || res.Result.Outcome != "done" {
		t.Fatalf("first: %+v", res.Result)
	}
	x.handler.changes.reader.forget()
	rep := x.prepare(t, x.request())
	if rep.Result == nil || rep.Result.Field != "slice" || !strings.Contains(rep.Result.Text, first.Preview.Name) {
		t.Fatalf("got %+v", rep.Result)
	}
	req := x.request()
	req.Slice = "The fictional docs site."
	rep = x.prepare(t, req)
	if rep.Preview == nil || rep.Preview.Name != "Example App · Coordinator 2 (Claude Code)" || !strings.Contains(rep.Preview.FirstMessage, "Your slice of it: The fictional docs site.") {
		t.Fatalf("second: %+v %+v", rep.Preview, rep.Result)
	}
	if !strings.Contains(coordinatorPreviewText(rep.Preview), "(existing)") {
		t.Fatalf("the existing agreement is not shown as existing:\n%s", coordinatorPreviewText(rep.Preview))
	}
}

func TestStudioCoordinatorConfirmReviewsAgainWhenTheBaseMoves(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	rep := x.prepare(t, x.request())
	x.git(t, "commit", "-q", "--allow-empty", "-m", "test: a later fictional commit")
	res := x.confirm(t, rep.Preview.Form)
	if res.Result == nil || res.Result.Outcome != "review_again" {
		t.Fatalf("got %+v", res.Result)
	}
	if len(x.starts) != 0 || len(x.launches(t).Entries) != 0 {
		t.Fatal("a changed review started or counted a launch")
	}
	if _, err := os.Lstat(rep.Preview.Worktree); !os.IsNotExist(err) {
		t.Fatalf("worktree created: %v", err)
	}
}

func TestStudioCoordinatorConfirmReviewsAgainWhenAPeerGoes(t *testing.T) {
	for name, change := range map[string]func(f *control.File){
		"completed": func(f *control.File) { f.Completed = true },
		"stopped":   func(f *control.File) { f.Stop = true },
	} {
		t.Run(name, func(t *testing.T) {
			x := newCoordinatorLaunchTest(t)
			rep := x.prepare(t, x.request())
			if rep.Preview == nil {
				t.Fatalf("prepare: %+v", rep.Result)
			}
			if _, err := control.Update(x.entry.StateDir, change); err != nil {
				t.Fatal(err)
			}
			if res := x.confirm(t, rep.Preview.Form); res.Result == nil || res.Result.Outcome != "review_again" || len(x.starts) != 0 {
				t.Fatalf("got %+v", res.Result)
			}
			if pairs := x.pairs(t); len(pairs.Pairs) != 0 {
				t.Fatalf("pairs allowed: %+v", pairs)
			}
		})
	}
}

func TestStudioCoordinatorExpiredReviewStartsNothing(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	rep := x.prepare(t, x.request())
	x.handler.changes.now = func() time.Time { return x.now.Add(panelHoldFormTTL + time.Second) }
	if res := x.confirm(t, rep.Preview.Form); res.Result == nil || res.Result.Outcome != "review_again" || len(x.starts) != 0 {
		t.Fatalf("got %+v", res.Result)
	}
}

func seedCoordinatorLaunches(t *testing.T, n int, at time.Time) {
	t.Helper()
	dir, err := coordinatorLaunchesDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		if err := saveCoordinatorLaunch(dir, coordinatorLaunchEntry{ID: fmt.Sprintf("example-%d", i), At: at, Loop: "example", Outcome: coordinatorLaunchUncertain}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStudioCoordinatorDailyCap(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	seedCoordinatorLaunches(t, 5, x.now.Add(-time.Hour))
	rep := x.prepare(t, x.request())
	if rep.Preview == nil || !strings.Contains(coordinatorPreviewText(rep.Preview), "6 of 6") {
		t.Fatalf("fifth: %+v", rep.Result)
	}
	seedCoordinatorLaunches(t, 6, x.now.Add(-2*time.Hour))
	if res := x.confirm(t, rep.Preview.Form); res.Result == nil || res.Result.Outcome != "refused" || !strings.Contains(res.Result.Text, "the most a day") || len(x.starts) != 0 {
		t.Fatalf("over the cap at confirm: %+v", res.Result)
	}
	if again := x.prepare(t, x.request()); again.Result == nil || !strings.Contains(again.Result.Text, "the most a day") {
		t.Fatalf("over the cap at prepare: %+v", again.Result)
	}
	if opts := x.handler.changes.studioCoordinatorOptions(); opts.Hold == "" || opts.Launches.Today != 6 {
		t.Fatalf("options %+v", opts)
	}
}

func TestStudioCoordinatorLaunchesOlderThanADayDoNotCount(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	seedCoordinatorLaunches(t, 6, x.now.Add(-25*time.Hour))
	if rep := x.prepare(t, x.request()); rep.Preview == nil {
		t.Fatalf("got %+v", rep.Result)
	}
}

func TestStudioCoordinatorUnreadableRecordRefuses(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	dir, err := coordinatorLaunchesDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, coordinatorLaunchesFile), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rep := x.prepare(t, x.request()); rep.Result == nil || !strings.Contains(rep.Result.Text, "cannot be read") {
		t.Fatalf("got %+v", rep.Result)
	}
}

func TestStudioCoordinatorOneLaunchAtATime(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	rep := x.prepare(t, x.request())
	dir, err := coordinatorLaunchesDir()
	if err != nil {
		t.Fatal(err)
	}
	held, err := acquireCoordinatorLaunch(dir)
	if err != nil {
		t.Fatal(err)
	}
	busy := x.prepare(t, x.request())
	res := x.confirm(t, rep.Preview.Form)
	held.Release()
	const want = "Another coordinator launch is running on this device. Nothing was started."
	if busy.Result == nil || busy.Result.Outcome != "refused" || busy.Result.Text != want {
		t.Fatalf("prepare got %+v", busy.Result)
	}
	if res.Result == nil || res.Result.Outcome != "refused" || res.Result.Text != want || len(x.starts) != 0 {
		t.Fatalf("got %+v", res.Result)
	}
}

func TestStudioCoordinatorUnknownStartHoldsAndCounts(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	x.startOut = exitFailed
	rep := x.prepare(t, x.request())
	res := x.confirm(t, rep.Preview.Form)
	if res.Result == nil || res.Result.Outcome != "uncertain" || !strings.Contains(res.Result.Text, "held for you") {
		t.Fatalf("got %+v", res.Result)
	}
	cfg, err := config.Load(x.starts[0])
	if err != nil {
		t.Fatal(err)
	}
	ctrl, err := control.Load(cfg.Loop.StateDir)
	if err != nil || !ctrl.AwaitingUser {
		t.Fatalf("not held: %+v %v", ctrl, err)
	}
	rec := x.launches(t)
	if len(rec.Entries) != 1 || rec.Entries[0].Outcome != coordinatorLaunchUncertain {
		t.Fatalf("record %+v", rec)
	}
	if len(x.starts) != 1 {
		t.Fatalf("retried: %v", x.starts)
	}
}

func TestStudioCoordinatorRefusesNonPersonSessions(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	x.handler.changes.personSession = func(string) bool { return false }
	if w := x.post(studioCoordinatorPrepare, x.request(), x.formToken(), x.session); w.Code != http.StatusForbidden {
		t.Fatalf("prepare: %d", w.Code)
	}
	if w := x.post(studioCoordinatorConfirm, studioCoordinatorConfirmRequest{}, "form", x.session); w.Code != http.StatusForbidden {
		t.Fatalf("confirm: %d", w.Code)
	}
	x.handler.changes.personSession = x.handler.state.personSession
	x.handler.changes.caller = "thr_example"
	if w := x.post(studioCoordinatorPrepare, x.request(), x.formToken(), x.session); w.Code != http.StatusForbidden {
		t.Fatalf("prepare from a BB thread's Studio: %d", w.Code)
	}
	x.handler.changes.caller, x.handler.changes.supervised = "", true
	if w := x.post(studioCoordinatorPrepare, x.request(), x.formToken(), x.session); w.Code != http.StatusForbidden {
		t.Fatalf("prepare from a supervised session's Studio: %d", w.Code)
	}
	remote := httptest.NewRecorder()
	x.handler.changes.supervised = false
	x.handler.changes.serveStudioCoordinatorOptions(remote, httptest.NewRequest(http.MethodGet, "/"+studioCoordinatorOptions, nil), x.session, true)
	if remote.Code != http.StatusForbidden {
		t.Fatalf("remote options: %d", remote.Code)
	}
	if w := x.post(studioCoordinatorPrepare, map[string]any{"project": x.project, "handsOff": true}, x.formToken(), x.session); w.Code != http.StatusBadRequest {
		t.Fatalf("an unknown field: %d", w.Code)
	}
	if w := x.post(studioCoordinatorPrepare, x.request(), "", x.session); w.Code != http.StatusForbidden {
		t.Fatalf("no form token: %d", w.Code)
	}
}

func TestStudioCoordinatorRefusedRemotely(t *testing.T) {
	h := newRemoteHarness(t)
	h.pairAndSignIn()
	if w := h.do(http.MethodGet, "/"+studioCoordinatorOptions, nil, nil); w.Code == http.StatusOK {
		t.Fatalf("remote options: %d %s", w.Code, w.Body.String())
	}
	body := strings.NewReader(`{"project":"/workspace/example-app"}`)
	if w := h.do(http.MethodPost, "/"+studioCoordinatorPrepare, body, nil); w.Code == http.StatusOK {
		t.Fatalf("remote prepare: %d %s", w.Code, w.Body.String())
	}
	if w := h.do(http.MethodPost, "/"+studioCoordinatorConfirm, strings.NewReader(`{}`), nil); w.Code == http.StatusOK {
		t.Fatalf("remote confirm: %d %s", w.Code, w.Body.String())
	}
}

func TestStudioCoordinatorOptions(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	x.telegram = true
	w := httptest.NewRecorder()
	x.handler.changes.serveStudioCoordinatorOptions(w, httptest.NewRequest(http.MethodGet, "/"+studioCoordinatorOptions, nil), x.session, false)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	var got studioCoordinatorOptionsReply
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Routes) != 3 || got.Routes[0].ID != "claude-sonnet-a" || !got.Telegram || got.Report != "telegram" || got.Launches.MaxPerDay != 6 || got.Hold != "" {
		t.Fatalf("options %+v", got)
	}
	if len(got.Peers) != 1 || got.Peers[0].Key != x.parentKey || got.Peers[0].Name != "Example API · Coordinator (Claude Code)" {
		t.Fatalf("peers %+v", got.Peers)
	}
	if !slices.Equal(got.Presets, []string{"standard", "local"}) {
		t.Fatalf("presets %v", got.Presets)
	}
	x.telegram = false
	if got := x.handler.changes.studioCoordinatorOptions(); got.Telegram || got.Report != "off" {
		t.Fatalf("without Telegram %+v", got)
	}
}

func TestStudioCoordinatorUsesTheSpellingKeptForTheFolder(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	dir, _ := projectNamesDir()
	if err := projectnames.Set(dir, x.project, "ExampleApp", time.Now()); err != nil {
		t.Fatal(err)
	}
	rep := x.prepare(t, x.request())
	if rep.Preview == nil || rep.Preview.Name != "ExampleApp · Coordinator (Claude Code)" {
		t.Fatalf("preview %+v %+v", rep.Preview, rep.Result)
	}
	if _, err := projectnames.Forget(dir, x.project); err != nil {
		t.Fatal(err)
	}
	if rep := x.prepare(t, x.request()); rep.Preview == nil || rep.Preview.Name != "Example App · Coordinator (Claude Code)" {
		t.Fatalf("after forget %+v %+v", rep.Preview, rep.Result)
	}
}

func TestStudioCoordinatorLaunchRefusesLaneSlotsTheReviewDidNotShow(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	rep := x.prepare(t, x.request())
	if rep.Preview == nil {
		t.Fatalf("no preview: %+v", rep.Result)
	}
	initLoop := studioCoordinatorInit
	t.Cleanup(func() { studioCoordinatorInit = initLoop })
	studioCoordinatorInit = func(ctx context.Context, args []string) (initReport, error) {
		args = slices.Clone(args)
		args[slices.Index(args, "--lane-slots")+1] = "3"
		return initLoop(ctx, args)
	}
	res := x.confirm(t, rep.Preview.Form)
	if res.Result == nil || res.Result.Outcome != "failed" || !strings.Contains(res.Result.Text, "lane slots differ from the review") || len(x.starts) != 0 {
		t.Fatalf("%+v, starts %v", res.Result, x.starts)
	}
}
