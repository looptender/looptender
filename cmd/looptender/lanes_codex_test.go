//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
	"github.com/looptender/looptender/internal/testexec"
)

const fakeLaneCodex = `#!/bin/sh
d=%[1]s
if [ -n "$LOOPTENDER_LANE_ID" ]; then
  cat > "$d/$LOOPTENDER_LANE_ID-prompt"
  pwd > "$d/$LOOPTENDER_LANE_ID-pwd"
  echo start >> "$d/$LOOPTENDER_LANE_ID-starts"
  printf '%%s\n' "$@" > "$d/$LOOPTENDER_LANE_ID-argv"
  echo '{"type":"thread.started","thread_id":"00000000-0000-4000-8000-0000000000c1"}'
  if [ "$LOOPTENDER_LANE_ID" = "limited" ]; then
    echo '{"type":"turn.failed","error":{"code":"usage_limit_reached","type":"usage_limit"}}'
    exit 1
  fi
  printf '%%s' '{"assignment":"docs","assignmentRevision":1,"declaredBy":"docs","declaredAt":"2030-01-02T03:04:05Z","outcome":"complete","availability":"available","blocker":"none","evidenceRefs":["example-pr-1"],"remainingRefs":[],"dependencyRefs":[],"nextOwner":"coordinator"}' > "$LOOPTENDER_LANE_HANDOFF"
  echo '{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}'
  exit 0
fi
cat >> "$d/parent-prompts"
printf '%%s\n' "$@" > "$d/parent-argv"
echo '{"type":"thread.started","thread_id":"00000000-0000-4000-8000-0000000000c2"}'
if [ -f "$d/parent-limit" ]; then
  echo '{"type":"turn.failed","error":{"code":"usage_limit_reached","type":"usage_limit"}}'
  exit 1
fi
echo '{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}'
`

func TestCodexLanesForACodexCoordinator(t *testing.T) {
	t.Setenv("CODEX_HOME", "/example/codex/inherited")
	f := newFixture(t)
	fake := filepath.Join(f.dir, "fake")
	os.Mkdir(fake, 0o700)
	codex := filepath.Join(f.dir, "bin", "codex-lanes")
	testexec.Script(t, codex, fmt.Sprintf(fakeLaneCodex, fake))
	repo := filepath.Join(f.dir, "repo")
	gitInit(t, repo)
	project := filepath.Join(f.dir, "project")
	os.Mkdir(project, 0o700)
	cfg := filepath.Join(f.dir, "coordinator.yaml")
	writeCfg := func(sandbox string) {
		write(t, cfg, fmt.Sprintf("version: 1\nloop:\n  name: example-coordinator\n  state_dir: coordinator-state\n  prompt: Continue the fictional coordination task.\n  adapter: codex\n  codex: {workdir: %s, cli: %s, model: example-model, sandbox: %s}\n", project, codex, sandbox), 0o600)
	}
	writeCfg("read-only")
	stateDir := filepath.Join(f.dir, "coordinator-state")
	brief := filepath.Join(f.dir, "brief.md")
	write(t, brief, "Fictional brief: update the example docs page.\n", 0o600)

	prevPerson, prevAdmit, prevAnswer := lanesEnableByPerson, lanesAdmitted, lanesEnableAnswer
	t.Cleanup(func() { lanesEnableByPerson, lanesAdmitted, lanesEnableAnswer = prevPerson, prevAdmit, prevAnswer })
	lanesAdmitted = func() (bool, string) { return true, "admitted" }
	lanesEnableByPerson = func() bool { return true }

	cli := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := run(context.Background(), args, &out, &errb)
		return code, out.String(), errb.String()
	}
	enable := []string{"lanes", "enable", "-c", cfg, "--max-active", "2", "--max-per-day", "4"}
	recorded := func() bool { _, exists, _ := nativelane.Load(stateDir); return exists }

	code, out, errs := cli(enable...)
	if code != exitFailed || !strings.Contains(out, "codex, the coordinator's own") || !strings.Contains(out, "primary (codex, example-model) refused") || !strings.Contains(errs, "no route") || recorded() {
		t.Fatalf("enable with a read-only route: %d\n%s\n%s", code, out, errs)
	}
	writeCfg("workspace-write")
	lanesEnableAnswer = strings.NewReader("n\n")
	code, out, _ = cli(enable...)
	for _, want := range []string{"Lanes for loop example-coordinator", "Sandbox         workspace-write", "its worktree; its handoff folder; temporary folders (/tmp, $TMPDIR);", "writable folders your own Codex configuration adds", "Caps            2 running, 4 a day", "Enable lanes for example-coordinator? [y/N]", "nothing written"} {
		if !strings.Contains(out, want) {
			t.Fatalf("review lacks %q:\n%s", want, out)
		}
	}
	if code != exitFailed || recorded() {
		t.Fatalf("a no was recorded: %d", code)
	}
	lanesEnableAnswer = strings.NewReader("y\n")
	if code, out, errs := cli(enable...); code != exitOK || !strings.Contains(out, "provider codex") {
		t.Fatalf("enable: %d %s %s", code, out, errs)
	}

	spawn := func(id string) (int, string, string) {
		return cli("lanes", "spawn", "-c", cfg, "--id", id, "--route", "primary", "--repo", repo, "--base", "main", "--branch", "lt/"+id, "--prompt-file", brief)
	}
	now := time.Now().UTC()
	state.SaveUsageLimit(stateDir, &state.UsageLimit{Target: "primary", Provider: "codex", ResetsAt: now.Add(time.Hour), ObservedAt: now})
	if code, _, errs := spawn("docs"); code != exitSkipped || !strings.Contains(errs, "usage limit until") {
		t.Fatalf("spawn into a spent window: %d %s", code, errs)
	}
	limitPath := filepath.Join(stateDir, state.UsageLimitFileName)
	for _, damaged := range []string{"", `{"target":"prim`, "not a record", "{}"} {
		write(t, limitPath, damaged, 0o600)
		code, _, errs := spawn("docs")
		if kept, err := os.ReadFile(limitPath); code != exitFailed || !strings.Contains(errs, state.UsageLimitFileName) || !strings.Contains(errs, "nothing started") || err != nil || string(kept) != damaged {
			t.Fatalf("spawn with a damaged usage limit %q: %d %s; left %q %v", damaged, code, errs, kept, err)
		}
	}
	state.SaveUsageLimit(stateDir, nil)

	if code, out, errs := spawn("docs"); code != exitOK || !strings.Contains(out, "lane docs running") {
		t.Fatalf("spawn: %d %s %s", code, out, errs)
	}
	if code, out, errs := spawn("limited"); code != exitOK {
		t.Fatalf("spawn: %d %s %s", code, out, errs)
	}
	for _, id := range []string{"docs", "limited"} {
		waitUntil(t, id+"'s turn to end", func() bool {
			st, err := runner.Dir(nativelane.TurnDir(stateDir, id)).Status()
			return err == nil && st.Phase == runner.Finished
		})
	}
	argv, _ := os.ReadFile(filepath.Join(fake, "docs-argv"))
	wantArgv := strings.Join([]string{"exec", "--json", "-m", "example-model", "-s", "workspace-write", "--add-dir", nativelane.OutDir(stateDir, "docs"), "-"}, "\n") + "\n"
	if string(argv) != wantArgv {
		t.Fatalf("lane argv:\n%s\nwant:\n%s", argv, wantArgv)
	}
	if b, _ := os.ReadFile(filepath.Join(fake, "docs-pwd")); filepath.Base(strings.TrimSpace(string(b))) != "worktree" {
		t.Fatalf("lane ran in %q", b)
	}
	if _, err := os.Stat(nativelane.HandoffPath(stateDir, "docs")); err != nil {
		t.Fatalf("handoff not in its folder: %v", err)
	}

	if code, out, errs := cli("enable", "-c", cfg); code != exitOK {
		t.Fatalf("enable loop: %d %s %s", code, out, errs)
	}
	if code, out, errs := cli("tick", "-c", cfg); code != exitOK {
		t.Fatalf("tick: %d %s %s", code, out, errs)
	}
	waitUntil(t, "the coordinator's wake", func() bool {
		b, _ := os.ReadFile(filepath.Join(fake, "parent-prompts"))
		return len(b) > 0
	})
	b, _ := os.ReadFile(filepath.Join(fake, "parent-prompts"))
	for _, want := range []string{"Looptender lane docs: settled, outcome complete", "Looptender lane limited: turn ended in error (rate_limit)"} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("wake lacks %q:\n%s", want, b)
		}
	}
	code, out, _ = cli("lanes", "show", "-c", cfg, "--json", "limited")
	var shown struct {
		Lane struct{ State, ErrorClass string }
	}
	if code != exitOK || json.Unmarshal([]byte(out), &shown) != nil || shown.Lane.State != "error" || shown.Lane.ErrorClass != "rate_limit" {
		t.Fatalf("show: %d %s", code, out)
	}
	code, out, _ = cli("lanes", "show", "-c", cfg, "--json", "docs")
	var docs struct {
		Lane   struct{ SessionID, SessionHome string }
		Resume *nativelane.Resume
	}
	if code != exitOK || json.Unmarshal([]byte(out), &docs) != nil || docs.Lane.SessionID != "00000000-0000-4000-8000-0000000000c1" || docs.Lane.SessionHome != "environment" ||
		docs.Resume == nil || !strings.HasSuffix(docs.Resume.Command, " && codex resume 00000000-0000-4000-8000-0000000000c1") || !strings.Contains(docs.Resume.Note, "CODEX_HOME") ||
		strings.Contains(out, "/example/codex/inherited") {
		t.Fatalf("show session: %d %s", code, out)
	}
	cli("tick", "-c", cfg)
	if b, _ := os.ReadFile(filepath.Join(fake, "limited-starts")); string(b) != "start\n" {
		t.Fatalf("a lane at a limit was started again: %q", b)
	}
	f2, _, _ := nativelane.Load(stateDir)
	for _, l := range f2.Lanes {
		if l.Route != "primary" {
			t.Fatalf("lane %s moved to route %s", l.ID, l.Route)
		}
	}
}

type codexRequestFixture struct {
	t                         *testing.T
	cfg, stateDir, repo, fake string
	brief                     string
}

func newCodexRequestFixture(t *testing.T) *codexRequestFixture {
	f := newFixture(t)
	fake := filepath.Join(f.dir, "fake")
	os.Mkdir(fake, 0o700)
	codex := filepath.Join(f.dir, "bin", "codex-lanes")
	testexec.Script(t, codex, fmt.Sprintf(fakeLaneCodex, fake))
	repo := filepath.Join(f.dir, "repo")
	gitInit(t, repo)
	cfg := filepath.Join(f.dir, "coordinator.yaml")
	write(t, cfg, fmt.Sprintf("version: 1\nloop:\n  name: example-coordinator\n  state_dir: coordinator-state\n  prompt: Continue the fictional coordination task.\n  adapter: codex\n  codex: {workdir: %s, cli: %s, model: example-model, sandbox: workspace-write}\n", repo, codex), 0o600)
	brief := filepath.Join(f.dir, "brief.md")
	write(t, brief, "Fictional brief: update the example docs page.\n", 0o600)
	prevPerson, prevAdmit, prevLoad := lanesEnableByPerson, lanesAdmitted, supervise.LaneStartAdmitted
	t.Cleanup(func() {
		lanesEnableByPerson, lanesAdmitted, supervise.LaneStartAdmitted = prevPerson, prevAdmit, prevLoad
	})
	lanesAdmitted = func() (bool, string) { return true, "admitted" }
	supervise.LaneStartAdmitted = func() bool { return true }
	lanesEnableByPerson = func() bool { return true }
	x := &codexRequestFixture{t: t, cfg: cfg, stateDir: filepath.Join(f.dir, "coordinator-state"), repo: repo, fake: fake, brief: brief}
	if code, out, errs := x.cli("lanes", "enable", "-c", cfg, "--max-active", "2", "--max-per-day", "4", "--yes"); code != exitOK || !strings.Contains(out, "this loop's supervisor, when the coordinator asks") || !strings.Contains(out, nativelane.RequestsDir(x.stateDir)) || !strings.Contains(out, "refused unstarted after 24h") {
		t.Fatalf("enable: %d %s %s", code, out, errs)
	}
	if fi, err := os.Lstat(nativelane.RequestsDir(x.stateDir)); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Fatalf("enable did not create the request folder: %v", err)
	}
	if code, out, errs := x.cli("enable", "-c", cfg); code != exitOK {
		t.Fatalf("enable loop: %d %s %s", code, out, errs)
	}
	return x
}

func (x *codexRequestFixture) cli(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

func (x *codexRequestFixture) request(id string) {
	x.t.Helper()
	x.t.Setenv("LOOPTENDER_SUPERVISED_LOOP", x.stateDir)
	defer os.Setenv("LOOPTENDER_SUPERVISED_LOOP", "")
	if code, out, errs := x.cli("lanes", "spawn", "-c", x.cfg, "--id", id, "--route", "primary", "--repo", x.repo, "--base", "main", "--branch", "lt/"+id, "--prompt-file", x.brief); code != exitOK || !strings.Contains(out, "lane "+id+" requested") {
		x.t.Fatalf("request: %d %s %s", code, out, errs)
	}
}

func (x *codexRequestFixture) laneStarted(id string) bool {
	_, err := os.Stat(nativelane.LaneDir(x.stateDir, id))
	return err == nil
}

func TestACodexCoordinatorRequestsAndTheSupervisorStarts(t *testing.T) {
	x := newCodexRequestFixture(t)
	x.t.Setenv("LOOPTENDER_SUPERVISED_LOOP", x.stateDir)
	if code, _, errs := x.cli("lanes", "spawn", "-c", x.cfg, "--id", "elsewhere", "--route", "primary", "--repo", filepath.Join(filepath.Dir(x.repo), "other-project"), "--base", "main", "--branch", "lt/elsewhere", "--prompt-file", x.brief); code == exitOK || !strings.Contains(errs, "own repositories") {
		t.Fatalf("a request for another repository: %d %s", code, errs)
	}
	os.Setenv("LOOPTENDER_SUPERVISED_LOOP", "")
	x.request("docs")
	if x.laneStarted("docs") {
		t.Fatal("the coordinator's command created the lane")
	}
	if code, out, _ := x.cli("lanes", "list", "-c", x.cfg); code != exitOK || !strings.Contains(out, "1 requested") || !strings.Contains(out, "docs\trequested") || !strings.Contains(out, "expires ") {
		t.Fatalf("list: %d %s", code, out)
	}
	if code, _, errs := x.cli("pause", "-c", x.cfg); code != exitOK {
		t.Fatalf("pause: %d %s", code, errs)
	}
	x.cli("tick", "-c", x.cfg)
	if checkedPendingCount(t, x.stateDir) != 1 || x.laneStarted("docs") {
		t.Fatal("a paused loop's check started a requested lane")
	}
	if code, _, errs := x.cli("resume", "-c", x.cfg); code != exitOK {
		t.Fatalf("resume: %d %s", code, errs)
	}
	if code, out, errs := x.cli("tick", "-c", x.cfg); code != exitOK {
		t.Fatalf("tick: %d %s %s", code, out, errs)
	}
	if checkedPendingCount(t, x.stateDir) != 0 || !x.laneStarted("docs") {
		t.Fatal("the request was not taken")
	}
	waitUntil(t, "the lane's turn to end", func() bool {
		st, err := runner.Dir(nativelane.TurnDir(x.stateDir, "docs")).Status()
		return err == nil && st.Phase == runner.Finished
	})
	if _, err := os.Stat(filepath.Join(x.fake, "parent-prompts")); err == nil {
		t.Fatal("the coordinator was woken while its requested lane ran")
	}
	if code, out, errs := x.cli("tick", "-c", x.cfg); code != exitOK {
		t.Fatalf("tick: %d %s %s", code, out, errs)
	}
	waitUntil(t, "the coordinator's wake", func() bool {
		b, _ := os.ReadFile(filepath.Join(x.fake, "parent-prompts"))
		return len(b) > 0
	})
	if b, _ := os.ReadFile(filepath.Join(x.fake, "parent-prompts")); !strings.Contains(string(b), "Looptender lane docs: settled, outcome complete") {
		t.Fatalf("wake:\n%s", b)
	}
	if b, _ := os.ReadFile(filepath.Join(x.fake, "parent-argv")); !strings.Contains(string(b), "--add-dir\n"+nativelane.RequestsDir(x.stateDir)+"\n") {
		t.Fatalf("coordinator argv lacks its request folder:\n%s", b)
	}
	if b, _ := os.ReadFile(filepath.Join(x.fake, "docs-argv")); strings.Contains(string(b), nativelane.RequestsDir(x.stateDir)) {
		t.Fatalf("a lane was given the request folder:\n%s", b)
	}
	x.cli("tick", "-c", x.cfg)
	if b, _ := os.ReadFile(filepath.Join(x.fake, "docs-starts")); string(b) != "start\n" {
		t.Fatalf("the lane was started %q", b)
	}
}

func TestAStoppedLoopStartsNoRequestedLane(t *testing.T) {
	x := newCodexRequestFixture(t)
	x.request("docs")
	if code, _, errs := x.cli("stop", "-c", x.cfg); code != exitOK {
		t.Fatalf("stop: %d %s", code, errs)
	}
	x.cli("tick", "-c", x.cfg)
	if x.laneStarted("docs") {
		t.Fatal("a stopped loop's check started a requested lane")
	}
	if checkedPendingCount(t, x.stateDir) != 0 {
		t.Fatal("a stop left the request pending")
	}
	if code, out, _ := x.cli("lanes", "list", "-c", x.cfg); code != exitOK || !strings.Contains(out, "docs\trefused\tthe loop was stopped") {
		t.Fatalf("list: %d %s", code, out)
	}
}

func TestALimitInTheSameCheckStartsNoRequestedLane(t *testing.T) {
	x := newCodexRequestFixture(t)
	write(t, filepath.Join(x.fake, "parent-limit"), "", 0o600)
	x.request("warmup")
	x.cli("tick", "-c", x.cfg)
	waitUntil(t, "the first lane's turn to end", func() bool {
		st, err := runner.Dir(nativelane.TurnDir(x.stateDir, "warmup")).Status()
		return err == nil && st.Phase == runner.Finished
	})
	x.cli("tick", "-c", x.cfg)
	waitUntil(t, "the coordinator's failed turn", func() bool {
		st, err := runner.Dir(filepath.Join(x.stateDir, "targets", "primary")).Status()
		return err == nil && (st.Phase == runner.Finished || st.Phase == runner.Crashed)
	})
	x.request("docs")
	code, out, errs := x.cli("tick", "-c", x.cfg)
	if !strings.Contains(out, `"state":"error"`) || !strings.Contains(out, "rate_limit") {
		t.Fatalf("the check did not find the coordinator at a limit: %d %s %s", code, out, errs)
	}
	if x.laneStarted("docs") {
		t.Fatal("a check that found the coordinator at a limit started a requested lane")
	}
	if checkedPendingCount(t, x.stateDir) != 1 {
		t.Fatal("the request did not wait")
	}
}

func TestAStopWrittenDuringTheCheckWins(t *testing.T) {
	x := newCodexRequestFixture(t)
	x.request("docs")
	stopped := false
	supervise.LaneStartAdmitted = func() bool {
		if !stopped {
			stopped = true
			if code, _, errs := x.cli("stop", "-c", x.cfg); code != exitOK {
				t.Errorf("stop: %d %s", code, errs)
			}
		}
		return true
	}
	x.cli("tick", "-c", x.cfg)
	if !stopped {
		t.Fatal("the check never reached the start step")
	}
	if x.laneStarted("docs") {
		t.Fatal("a stop written during the check did not win")
	}
}

func TestAFailedWakeSendStartsNoRequestedLane(t *testing.T) {
	x := newCodexRequestFixture(t)
	x.request("warmup")
	x.cli("tick", "-c", x.cfg)
	waitUntil(t, "the first lane's turn to end", func() bool {
		st, err := runner.Dir(nativelane.TurnDir(x.stateDir, "warmup")).Status()
		return err == nil && st.Phase == runner.Finished
	})
	x.request("docs")
	held, err := lock.AcquireNamed(filepath.Join(x.stateDir, "targets", "primary"), "turn")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	code, out, errs := x.cli("tick", "-c", x.cfg)
	if !strings.Contains(out, `"action":"wake"`) || !strings.Contains(errs+out, "turn lock is not available") {
		t.Fatalf("the check did not try and fail to wake the coordinator: %d %s %s", code, out, errs)
	}
	if x.laneStarted("docs") {
		t.Fatal("a check whose wake send failed started a requested lane")
	}
	if checkedPendingCount(t, x.stateDir) != 1 {
		t.Fatal("the request did not wait")
	}
}

func TestALoopWithoutLanesGetsNoRequestFolder(t *testing.T) {
	f := newFixture(t)
	fake := filepath.Join(f.dir, "fake")
	os.Mkdir(fake, 0o700)
	codex := filepath.Join(f.dir, "bin", "codex-lanes")
	testexec.Script(t, codex, fmt.Sprintf(fakeLaneCodex, fake))
	repo := filepath.Join(f.dir, "repo")
	gitInit(t, repo)
	cfg := filepath.Join(f.dir, "coordinator.yaml")
	write(t, cfg, fmt.Sprintf("version: 1\nloop:\n  name: example-coordinator\n  state_dir: coordinator-state\n  prompt: Continue the fictional coordination task.\n  adapter: codex\n  codex: {workdir: %s, cli: %s, model: example-model, sandbox: workspace-write}\n", repo, codex), 0o600)
	var out, errb bytes.Buffer
	if code := run(context.Background(), []string{"enable", "-c", cfg}, &out, &errb); code != exitOK {
		t.Fatalf("enable loop: %d %s", code, errb.String())
	}
	if code := run(context.Background(), []string{"tick", "-c", cfg}, &out, &errb); code != exitOK || !strings.Contains(out.String(), `"action":"wake"`) {
		t.Fatalf("tick: %d %s %s", code, out.String(), errb.String())
	}
	if _, err := os.Lstat(nativelane.RequestsDir(filepath.Join(f.dir, "coordinator-state"))); !os.IsNotExist(err) {
		t.Fatalf("a check of a loop without lanes made a request folder: %v", err)
	}
}

func checkedPendingCount(t *testing.T, dir string) int {
	t.Helper()
	n, err := nativelane.PendingCount(dir)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMigrateKnowsTheLaneRequestLock(t *testing.T) {
	x := newCodexRequestFixture(t)
	x.request("docs")
	name := nativelane.RequestLockName + ".lock"
	if _, err := os.Lstat(filepath.Join(nativelane.RequestsDir(x.stateDir), name)); err != nil {
		t.Fatal(err)
	}
	if !migrateIsLock(name) {
		t.Fatalf("%s must be registered in migrateLockNames", name)
	}
}

func TestIncompleteLaneRequestScan(t *testing.T) {
	x := newCodexRequestFixture(t)
	x.request("docs")
	dir := nativelane.RequestsDir(x.stateDir)
	for i := range 4096 {
		write(t, filepath.Join(dir, fmt.Sprintf(".tmp-example-%d", i)), "", 0600)
	}
	for _, args := range [][]string{{"lanes", "list", "-c", x.cfg}, {"lanes", "list", "-c", x.cfg, "--json"}, {"lanes", "show", "-c", x.cfg, "docs"}} {
		code, out, errs := x.cli(args...)
		if code != exitFailed || out != "" || !strings.Contains(errs, "scan incomplete") {
			t.Fatalf("%s: %d %s %s", args, code, out, errs)
		}
	}
	if line := lanesStatusLine(x.stateDir); !strings.Contains(line, "request count unavailable") {
		t.Fatal(line)
	}
	code, out, errs := x.cli("tick", "-c", x.cfg)
	var result struct{ Action, Reason string }
	if code != exitOK || json.Unmarshal([]byte(out), &result) != nil || result.Action != "none" || result.Reason != "child status unverified" {
		t.Fatalf("tick: %d %s %s", code, out, errs)
	}
	if x.laneStarted("docs") {
		t.Fatal("started a lane from an incomplete scan")
	}
	if _, err := os.Stat(filepath.Join(x.fake, "parent-prompts")); !os.IsNotExist(err) {
		t.Fatal("unexpected wake", err)
	}
}
