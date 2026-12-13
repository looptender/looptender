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

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/testexec"
)

const fakeRecordLaneClaude = `#!/bin/sh
d=%[1]s
if [ -n "$LOOPTENDER_LANE_ID" ]; then
  cat > /dev/null
  pwd > "$d/lane-pwd"
  i=0
  while [ ! -f "$d/release" ] && [ $i -lt 1200 ]; do sleep 0.05; i=$((i+1)); done
  echo "fictional change" > example.txt
  git add example.txt && git -c user.name=Example -c user.email=example@example.com commit -q -m "fictional lane change"
  printf '%%s' '{"assignment":"docs","assignmentRevision":1,"declaredBy":"docs","declaredAt":"2030-01-02T03:04:05Z","outcome":"complete","availability":"available","blocker":"none","evidenceRefs":["example-pr-1"],"remainingRefs":[],"dependencyRefs":[],"nextOwner":"coordinator"}' > "$LOOPTENDER_LANE_HANDOFF"
  echo "Fictional report." > "$(dirname "$LOOPTENDER_LANE_HANDOFF")/report.md"
  echo '{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-00000000000a","result":"done"}'
  exit 0
fi
cat >> "$d/parent-prompts"
echo '{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-00000000000b","result":"ok"}'
`

type recordRig struct {
	cfg, stateDir, fake, repo string
	cli                       func(args ...string) (int, string, string)
}

func runRecordLane(t *testing.T, beforeRelease func(r recordRig)) recordRig {
	t.Helper()
	f := newFixture(t)
	fake := filepath.Join(f.dir, "fake")
	os.Mkdir(fake, 0o700)
	claude := filepath.Join(f.dir, "bin", "claude-lanes")
	testexec.Script(t, claude, fmt.Sprintf(fakeRecordLaneClaude, fake))
	repo := filepath.Join(f.dir, "repo")
	gitInit(t, repo)
	if out, err := exec.Command("git", "-C", repo, "remote", "add", "origin", "https://example-user:example-token@git.example.com/example/app.git").CombinedOutput(); err != nil {
		t.Fatalf("remote: %v %s", err, out)
	}
	project := filepath.Join(f.dir, "project")
	os.Mkdir(project, 0o700)
	cfg := filepath.Join(f.dir, "coordinator.yaml")
	write(t, cfg, fmt.Sprintf("version: 1\nloop:\n  name: example-coordinator\n  state_dir: coordinator-state\n  prompt: Continue the fictional coordination task.\n  adapter: claude\n  claude: {workdir: %s, cli: %s}\n", project, claude), 0o600)
	brief := filepath.Join(f.dir, "brief.md")
	write(t, brief, "Fictional brief: update the example docs page.\n", 0o600)
	prevPerson, prevAdmit := lanesEnableByPerson, lanesAdmitted
	t.Cleanup(func() { lanesEnableByPerson, lanesAdmitted = prevPerson, prevAdmit })
	lanesAdmitted = func() (bool, string) { return true, "admitted" }
	lanesEnableByPerson = func() bool { return true }
	r := recordRig{cfg: cfg, stateDir: filepath.Join(f.dir, "coordinator-state"), fake: fake, repo: repo}
	r.cli = func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := run(context.Background(), args, &out, &errb)
		return code, out.String(), errb.String()
	}
	if code, out, errs := r.cli("lanes", "enable", "-c", cfg, "--max-active", "1", "--max-per-day", "4", "--yes"); code != exitOK {
		t.Fatalf("enable: %d %s %s", code, out, errs)
	}
	if code, out, errs := r.cli("lanes", "spawn", "-c", cfg, "--id", "docs", "--route", "primary", "--repo", repo, "--base", "main", "--branch", "lt/docs", "--prompt-file", brief); code != exitOK {
		t.Fatalf("spawn: %d %s %s", code, out, errs)
	}
	waitUntil(t, "the lane's turn to start", func() bool { _, err := os.Stat(filepath.Join(fake, "lane-pwd")); return err == nil })
	if code, out, errs := r.cli("lanes", "show", "-c", cfg, "docs"); code != exitOK || !strings.Contains(out, "record: written when the lane settles") {
		t.Fatalf("show while running: %d %s %s", code, out, errs)
	}
	if code, out, errs := r.cli("enable", "-c", cfg); code != exitOK {
		t.Fatalf("enable loop: %d %s %s", code, out, errs)
	}
	if beforeRelease != nil {
		beforeRelease(r)
	}
	write(t, filepath.Join(fake, "release"), "", 0o600)
	waitUntil(t, "the lane's turn to end", func() bool {
		st, err := runner.Dir(nativelane.TurnDir(r.stateDir, "docs")).Status()
		return err == nil && st.Phase == runner.Finished
	})
	if code, out, errs := r.cli("tick", "-c", cfg); code != exitOK {
		t.Fatalf("tick: %d %s %s", code, out, errs)
	}
	waitUntil(t, "the coordinator's wake", func() bool {
		b, _ := os.ReadFile(filepath.Join(fake, "parent-prompts"))
		return bytes.Contains(b, []byte("Looptender lane docs: settled, outcome complete"))
	})
	return r
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

func TestASettledLaneLeavesOneRecordFindableByCommit(t *testing.T) {
	r := runRecordLane(t, nil)
	worktree := filepath.Join(nativelane.LaneDir(r.stateDir, "docs"), "worktree")
	head := gitOut(t, worktree, "rev-parse", "HEAD")
	base := gitOut(t, r.repo, "rev-parse", "main")
	if head == base {
		t.Fatal("the fictional lane made no commit")
	}

	code, pub, errs := r.cli("lanes", "record", "-c", r.cfg, "docs", "--publishable", "--json")
	stored, _ := os.ReadFile(filepath.Join(nativelane.RecordsDir(r.stateDir, "docs"), nativelane.RecordName))
	if code != exitOK || pub != string(stored) {
		t.Fatalf("publishable: %d %q %s, stored %q", code, pub, errs, stored)
	}
	var rec struct {
		RecordVersion string
		Draft         bool
		Base          struct{ Commit string }
		Head          struct {
			Commit, Branch  string
			OnSpawnedBranch bool
		}
		Outcome       struct{ State, Outcome string }
		HandoffSha256 string
		ReportSha256  string
		Repository    struct {
			URL       *string
			URLSha256 string
		}
	}
	if err := json.Unmarshal(stored, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.RecordVersion != nativelane.RecordVersion || !rec.Draft || rec.Head.Commit != head || rec.Head.Branch != "lt/docs" || !rec.Head.OnSpawnedBranch || rec.Base.Commit != base ||
		rec.Outcome.State != "settled" || rec.Outcome.Outcome != "complete" || rec.HandoffSha256 == "" || rec.ReportSha256 == "" || rec.Repository.URL != nil || rec.Repository.URLSha256 == "" {
		t.Fatalf("record %s", stored)
	}
	for _, private := range []string{r.stateDir, worktree, "example-token", "example-user", "git.example.com", "primary", "Fictional"} {
		if strings.Contains(pub, private) {
			t.Errorf("publishable form holds %q", private)
		}
	}

	code, local, _ := r.cli("lanes", "record", "-c", r.cfg, "--json", "docs")
	storedLocal, _ := os.ReadFile(filepath.Join(nativelane.RecordsDir(r.stateDir, "docs"), nativelane.LocalRecordName))
	if code != exitOK || local != string(storedLocal) || !strings.Contains(local, `"routeId":"primary"`) || !strings.Contains(local, `"repositoryUrl":"https://git.example.com/example/app.git"`) || strings.Contains(local, "example-token") {
		t.Fatalf("local: %d %s", code, local)
	}
	code, text, _ := r.cli("lanes", "record", "-c", r.cfg, "docs")
	if code != exitOK || !strings.Contains(text, "head            "+head) || !strings.Contains(text, "branch          lt/docs, still on it: true") || !strings.Contains(text, "pull request    unknown (no_structured_source)") {
		t.Fatalf("text: %d %s", code, text)
	}

	code, found, _ := r.cli("lanes", "records", "-c", r.cfg, "--commit", head[:10], "--json")
	var hits struct{ Records []nativelane.CommitMatch }
	if code != exitOK || json.Unmarshal([]byte(found), &hits) != nil || len(hits.Records) != 1 || hits.Records[0].Lane != "docs" || hits.Records[0].HeadCommit != head {
		t.Fatalf("records: %d %s", code, found)
	}
	if code, none, _ := r.cli("lanes", "records", "-c", r.cfg, "--commit", base); code != exitOK || !strings.Contains(none, "no lane record") {
		t.Fatalf("base lookup: %d %s", code, none)
	}
	if code, _, _ := r.cli("lanes", "records", "-c", r.cfg, "--commit", "xyz"); code != exitUsage {
		t.Fatalf("bad commit accepted: %d", code)
	}
	code, shown, _ := r.cli("lanes", "show", "-c", r.cfg, "docs")
	if code != exitOK || !strings.Contains(shown, "record: written, head "+head) {
		t.Fatalf("show: %d %s", code, shown)
	}

	r.cli("tick", "-c", r.cfg)
	again, _ := os.ReadFile(filepath.Join(nativelane.RecordsDir(r.stateDir, "docs"), nativelane.RecordName))
	if !bytes.Equal(again, stored) {
		t.Fatal("a later check rewrote the record")
	}
}

func TestARecordThatCannotBeWrittenDoesNotHoldUpTheLane(t *testing.T) {
	var recordsDir string
	r := runRecordLane(t, func(r recordRig) {
		recordsDir = nativelane.RecordsDir(r.stateDir, "docs")
		if err := os.Chmod(recordsDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(recordsDir, 0o700) })
	})
	if _, err := os.Stat(filepath.Join(recordsDir, nativelane.RecordName)); !os.IsNotExist(err) {
		t.Fatalf("record exists: %v", err)
	}
	code, out, _ := r.cli("lanes", "show", "-c", r.cfg, "--json", "docs")
	var shown struct {
		Lane struct {
			State, Outcome string
			Announced      bool
		}
		Record struct {
			Written bool
			Reason  string
			Text    string
		}
	}
	if code != exitOK || json.Unmarshal([]byte(out), &shown) != nil || shown.Lane.State != "settled" || shown.Lane.Outcome != "complete" || !shown.Lane.Announced ||
		shown.Record.Written || shown.Record.Reason == "" || !strings.HasPrefix(shown.Record.Text, "record: not written (") {
		t.Fatalf("show: %d %s", code, out)
	}
	code, text, _ := r.cli("lanes", "show", "-c", r.cfg, "docs")
	if code != exitOK || !strings.Contains(text, "record: not written (") {
		t.Fatalf("show text: %d %s", code, text)
	}
	if code, _, errs := r.cli("lanes", "record", "-c", r.cfg, "docs"); code != exitFailed || !strings.Contains(errs, "has no record; record: not written (") {
		t.Fatalf("record: %d %s", code, errs)
	}
}
