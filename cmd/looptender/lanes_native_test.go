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

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/testexec"
)

const fakeLaneClaude = `#!/bin/sh
d=%[1]s
if [ -n "$LOOPTENDER_LANE_ID" ]; then
  cat > "$d/lane-prompt"
  pwd > "$d/lane-pwd"
  i=0
  while [ ! -f "$d/release" ] && [ $i -lt 1200 ]; do sleep 0.05; i=$((i+1)); done
  printf '%%s' '{"assignment":"docs","assignmentRevision":1,"declaredBy":"docs","declaredAt":"2030-01-02T03:04:05Z","outcome":"complete","availability":"available","blocker":"none","evidenceRefs":["example-pr-1","commit 0123456789abcdef0123456789abcdef01234567"],"remainingRefs":[],"dependencyRefs":[],"nextOwner":"coordinator"}' > "$LOOPTENDER_LANE_HANDOFF"
  echo '{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-00000000000a","result":"done"}'
  exit 0
fi
cat >> "$d/parent-prompts"
echo '{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-00000000000b","result":"ok"}'
`

func gitInit(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main", dir},
		{"-C", dir, "-c", "user.name=Example", "-c", "user.email=example@example.com", "commit", "-q", "--allow-empty", "-m", "fictional start"},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(60 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestNativeLaneEndToEnd(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	f := newFixture(t)
	fake := filepath.Join(f.dir, "fake")
	os.Mkdir(fake, 0o700)
	claude := filepath.Join(f.dir, "bin", "claude-lanes")
	testexec.Script(t, claude, fmt.Sprintf(fakeLaneClaude, fake))
	repo := filepath.Join(f.dir, "repo")
	gitInit(t, repo)
	project := filepath.Join(f.dir, "project")
	os.Mkdir(project, 0o700)
	cfg := filepath.Join(f.dir, "coordinator.yaml")
	write(t, cfg, fmt.Sprintf("version: 1\nloop:\n  name: example-coordinator\n  state_dir: coordinator-state\n  prompt: Continue the fictional coordination task.\n  adapter: claude\n  claude: {workdir: %s, cli: %s}\n", project, claude), 0o600)
	stateDir := filepath.Join(f.dir, "coordinator-state")
	brief := filepath.Join(f.dir, "brief.md")
	write(t, brief, "Fictional brief: update the example docs page.\n", 0o600)

	prevPerson, prevAdmit := lanesEnableByPerson, lanesAdmitted
	t.Cleanup(func() { lanesEnableByPerson, lanesAdmitted = prevPerson, prevAdmit })
	lanesAdmitted = func() (bool, string) { return true, "admitted" }

	cli := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := run(context.Background(), args, &out, &errb)
		return code, out.String(), errb.String()
	}
	spawn := []string{"lanes", "spawn", "-c", cfg, "--id", "docs", "--route", "primary", "--repo", repo, "--base", "main", "--branch", "lt/docs", "--prompt-file", brief}

	if code, _, errs := cli(spawn...); code != exitFailed || !strings.Contains(errs, "not enabled") {
		t.Fatalf("spawn before enable: %d %s", code, errs)
	}
	lanesEnableByPerson = func() bool { return false }
	if code, _, errs := cli("lanes", "enable", "-c", cfg, "--max-active", "1", "--max-per-day", "4", "--yes"); code != exitFailed || !strings.Contains(errs, "person's action") {
		t.Fatalf("enable by an agent: %d %s", code, errs)
	}
	lanesEnableByPerson = func() bool { return true }
	if code, out, errs := cli("lanes", "enable", "-c", cfg, "--max-active", "1", "--max-per-day", "4", "--yes"); code != exitOK || !strings.Contains(out, "Network         Looptender adds no limit: unless those settings do, lanes can reach any network address\n") || !strings.Contains(out, "may reach the local services of your user on this computer") {
		t.Fatalf("enable: %d %s %s", code, out, errs)
	}
	t.Setenv("LOOPTENDER_SUPERVISED_LOOP", filepath.Join(f.dir, "another-state"))
	if code, _, errs := cli(spawn...); code != exitFailed || !strings.Contains(errs, "its own loop") {
		t.Fatalf("spawn from another loop: %d %s", code, errs)
	}
	t.Setenv("LOOPTENDER_SUPERVISED_LOOP", "")

	if code, out, errs := cli(spawn...); code != exitOK || !strings.Contains(out, "lane docs running") || !strings.Contains(out, "\nsee it in: Studio → Work → example-coordinator → docs\n") {
		t.Fatalf("spawn: %d %s %s", code, out, errs)
	}
	worktree := filepath.Join(nativelane.LaneDir(stateDir, "docs"), "worktree")
	waitUntil(t, "the lane's turn to start", func() bool { _, err := os.Stat(filepath.Join(fake, "lane-pwd")); return err == nil })
	if b, _ := os.ReadFile(filepath.Join(fake, "lane-pwd")); filepath.Base(strings.TrimSpace(string(b))) != "worktree" {
		t.Fatalf("lane ran in %q, want its worktree", b)
	}
	if out, err := exec.Command("git", "-C", worktree, "branch", "--show-current").Output(); err != nil || strings.TrimSpace(string(out)) != "lt/docs" {
		t.Fatalf("worktree branch %q %v", out, err)
	}
	if b, _ := os.ReadFile(filepath.Join(fake, "lane-prompt")); !strings.Contains(string(b), "Fictional brief") {
		t.Fatalf("lane prompt %q", b)
	}
	second := append([]string(nil), spawn...)
	second[5] = "tests"
	if code, _, errs := cli(second...); code != exitSkipped {
		t.Fatalf("second spawn: %d %s", code, errs)
	}

	if code, out, _ := cli("lanes", "list", "-c", cfg); code != exitOK || !strings.Contains(out, "1 running") || !strings.Contains(out, "docs\trunning") || !strings.Contains(out, "  see it in: Studio → Work → example-coordinator → docs\n") {
		t.Fatalf("list: %d %s", code, out)
	}

	if code, out, errs := cli("enable", "-c", cfg); code != exitOK {
		t.Fatalf("enable loop: %d %s %s", code, out, errs)
	}
	if code, out, errs := cli("tick", "-c", cfg); code != exitOK {
		t.Fatalf("tick: %d %s %s", code, out, errs)
	}
	if _, err := os.Stat(filepath.Join(fake, "parent-prompts")); err == nil {
		t.Fatal("the coordinator was woken while its lane ran")
	}
	if code, out, _ := cli("status", "-c", cfg); code != exitOK && code != exitFailed || !strings.Contains(out, "lanes: 1 running") {
		t.Fatalf("status: %d %s", code, out)
	}

	write(t, filepath.Join(fake, "release"), "", 0o600)
	waitUntil(t, "the lane's turn to end", func() bool {
		st, err := runner.Dir(nativelane.TurnDir(stateDir, "docs")).Status()
		return err == nil && st.Phase == runner.Finished
	})
	if code, out, errs := cli("tick", "-c", cfg); code != exitOK {
		t.Fatalf("tick: %d %s %s", code, out, errs)
	}
	waitUntil(t, "the coordinator's wake", func() bool {
		b, _ := os.ReadFile(filepath.Join(fake, "parent-prompts"))
		return len(b) > 0
	})
	b, _ := os.ReadFile(filepath.Join(fake, "parent-prompts"))
	for _, want := range []string{"[looptender:lanes-finished count=1]", "Looptender lane docs: settled, outcome complete", "lanes show -c " + cfg + " docs"} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("wake lacks %q:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), "done") {
		t.Fatalf("the lane's output reached the coordinator:\n%s", b)
	}

	code, out, _ := cli("lanes", "show", "-c", cfg, "--json", "docs")
	var shown struct {
		Lane struct {
			State, Outcome, SessionID, SessionHome, Studio string
			Announced                                      bool
		}
		EvidenceCommits []nativelane.EvidenceCommit
		Resume          *nativelane.Resume
	}
	if code != exitOK || json.Unmarshal([]byte(out), &shown) != nil || shown.Lane.State != "settled" || shown.Lane.Outcome != "complete" || !shown.Lane.Announced {
		t.Fatalf("show: %d %s", code, out)
	}
	if shown.Lane.Studio != "Studio → Work → example-coordinator → docs" || shown.Lane.SessionID != "00000000-0000-4000-8000-00000000000a" || shown.Lane.SessionHome != "default" || shown.Resume == nil ||
		shown.Resume.Command != "cd '"+worktree+"' && claude --resume 00000000-0000-4000-8000-00000000000a" || shown.Resume.Note != "" {
		t.Fatalf("show session: %s", out)
	}
	if c := shown.EvidenceCommits; len(c) != 1 || c[0].Commit != "0123456789abcdef0123456789abcdef01234567" || c[0].Result != nativelane.EvidenceNotFound {
		t.Fatalf("show evidence: %s", out)
	}
	if code, out, _ := cli("lanes", "show", "-c", cfg, "docs"); code != exitOK ||
		!strings.Contains(out, "evidence commit 0123456789abcdef0123456789abcdef01234567: NOT FOUND in the lane's own repository\n") ||
		!strings.Contains(out, "session: 00000000-0000-4000-8000-00000000000a (saved in the provider's default folder)\n") ||
		!strings.Contains(out, "resume: cd '"+worktree+"' && claude --resume 00000000-0000-4000-8000-00000000000a\n") {
		t.Fatalf("show text: %d %s", code, out)
	}
	waitUntil(t, "the coordinator's turn to end", func() bool {
		st, err := runner.Dir(filepath.Join(stateDir, "runner")).Status()
		return err != nil || st.Phase != runner.Running
	})
	before, _ := os.ReadFile(filepath.Join(fake, "parent-prompts"))
	cli("tick", "-c", cfg)
	time.Sleep(200 * time.Millisecond)
	after, _ := os.ReadFile(filepath.Join(fake, "parent-prompts"))
	if strings.Count(string(after), "lanes-finished") != strings.Count(string(before), "lanes-finished") {
		t.Fatalf("the lane was announced twice:\n%s", after)
	}
	if _, err := os.Stat(worktree); err != nil {
		t.Fatalf("worktree: %v", err)
	}
}

func TestLanesShowSaysWhyAHandoffWasNotAccepted(t *testing.T) {
	f := newFixture(t)
	cfg := filepath.Join(f.dir, "coordinator.yaml")
	write(t, cfg, fmt.Sprintf("version: 1\nloop:\n  name: example-coordinator\n  state_dir: coordinator-state\n  prompt: Continue the fictional coordination task.\n  adapter: claude\n  claude: {workdir: %s}\n", f.dir), 0o600)
	stateDir := filepath.Join(f.dir, "coordinator-state")
	if err := os.MkdirAll(nativelane.OutDir(stateDir, "docs"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(nativelane.Dir(stateDir), "lanes.json"), `{"version":1,"enabled":true,"maxActive":1,"maxPerDay":4,"lanes":[{"id":"docs","loop":"example-coordinator","route":"primary","adapter":"claude","backend":"headless","repo":"/example/repo","base":"main","branch":"lt/docs","worktree":"/example/worktree","spawnedAt":"2030-01-02T03:04:05Z","state":"no_handoff"}]}`, 0o600)
	write(t, nativelane.HandoffPath(stateDir, "docs"), `{"lane":"docs","status":"merged","pr":12}`, 0o600)
	cli := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := run(context.Background(), args, &out, &errb)
		return code, out.String(), errb.String()
	}
	code, out, errs := cli("lanes", "show", "-c", cfg, "docs")
	if code != exitOK || !strings.Contains(out, "handoff not accepted: the handoff has fields the lane handoff schema does not define: lane, pr, status (read "+nativelane.HandoffPath(stateDir, "docs")+")") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	code, out, _ = cli("lanes", "show", "-c", cfg, "--json", "docs")
	if code != exitOK || !strings.Contains(out, `"handoffNotAccepted":"the handoff has fields`) {
		t.Fatalf("json: %d %s", code, out)
	}
	if err := os.RemoveAll(nativelane.OutDir(stateDir, "docs")); err != nil {
		t.Fatal(err)
	}
	write(t, nativelane.LegacyHandoffPath(stateDir, "docs"), `{"assignment":"docs","declaredBy":"docs"}`, 0o600)
	code, out, errs = cli("lanes", "show", "-c", cfg, "docs")
	if code != exitOK || !strings.Contains(out, "handoff not accepted: the handoff is missing required fields: assignmentRevision") || !strings.Contains(out, "(read "+nativelane.LegacyHandoffPath(stateDir, "docs")+")") {
		t.Fatalf("legacy: %d %s %s", code, out, errs)
	}
	if err := os.Remove(nativelane.LegacyHandoffPath(stateDir, "docs")); err != nil {
		t.Fatal(err)
	}
	code, out, _ = cli("lanes", "show", "-c", cfg, "--json", "docs")
	if code != exitOK || !strings.Contains(out, `"handoffNotAccepted":"no handoff file was written"`) {
		t.Fatalf("neither: %d %s", code, out)
	}
}

func TestAntigravityLaneEnableReviewAndSpawnGate(t *testing.T) {
	f := newFixture(t)
	cfg := filepath.Join(f.dir, "example.yaml")
	brief := filepath.Join(f.dir, "brief.md")
	write(t, brief, "Update the example.\n", 0600)
	oldPerson, oldAdmission := lanesEnableByPerson, lanesAdmitted
	t.Cleanup(func() { lanesEnableByPerson, lanesAdmitted = oldPerson, oldAdmission })
	lanesAdmitted = func() (bool, string) { return true, "admitted" }
	person := false
	lanesEnableByPerson = func() bool { return person }
	call := func(want int, args ...string) string {
		t.Helper()
		var out, errs bytes.Buffer
		if code := run(context.Background(), args, &out, &errs); code != want {
			t.Fatalf("%d: %s %s", code, out.String(), errs.String())
		}
		return out.String() + errs.String()
	}
	enable := []string{"lanes", "enable", "-c", cfg, "--max-active", "1", "--max-per-day", "1", "--yes"}
	for _, mode := range []string{"", "default", "plan", "accept-edits"} {
		setting := ""
		if mode != "" {
			setting = ", mode: " + mode
		}
		write(t, cfg, fmt.Sprintf("version: 1\nloop:\n  name: example-loop\n  state_dir: state\n  prompt: Continue the example.\n  adapter: antigravity\n  antigravity: {workdir: %s, cli: example-agy, model: gemini-4-neon, effort: medium%s}\n", f.dir, setting), 0600)
		person = false
		if out := call(exitFailed, enable...); !strings.Contains(out, "person's action") {
			t.Fatal(out)
		}
		person = true
		if mode != "accept-edits" {
			if out := call(exitFailed, enable...); !strings.Contains(out, "no route") || !strings.Contains(out, "antigravity.mode: accept-edits") {
				t.Fatal(out)
			}
			continue
		}
		out := call(exitOK, enable...)
		for _, want := range []string{"antigravity, the coordinator's own", "gemini-4-neon medium", "file edits only", "commands still ask", "handoff folder as --add-dir", "shared with the coordinator", "never moves", "live turn"} {
			if !strings.Contains(out, want) {
				t.Fatal(want, out)
			}
		}
	}
	if out := call(exitFailed, "lanes", "spawn", "-c", cfg, "--id", "docs", "--route", "primary", "--repo", f.dir, "--base", "HEAD", "--branch", "example/docs", "--prompt-file", brief); !strings.Contains(out, "live turn") {
		t.Fatal(out)
	}
}
