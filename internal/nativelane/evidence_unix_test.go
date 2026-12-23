//go:build unix

package nativelane

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const absentCommit = "0123456789abcdef0123456789abcdef01234567"

func TestEvidenceCommitsAreReadFromTheRefs(t *testing.T) {
	full := "89abcdef0123456789abcdef0123456789abcdef"
	for _, c := range []struct {
		ref  string
		want []string
		link bool
	}{
		{full, []string{full}, false},
		{" 89ABCDEF ", []string{"89abcdef"}, false},
		{"commit 89abcde", []string{"89abcde"}, false},
		{"Commit: `89abcde`, tests pass", []string{"89abcde"}, false},
		{"head 1234567 of the fictional branch", []string{"1234567"}, false},
		{"commit 89abcde and commit 1234567", []string{"89abcde", "1234567"}, false},
		{"lt/docs at " + full, []string{full}, false},
		{"https://git.example.com/example/app/commit/" + full, []string{full}, true},
		{"https://git.example.com/example/app/pull/12", nil, false},
		{"1234567", nil, false},
		{"effaced", nil, false},
		{"commit effaced", nil, false},
		{"sha256 " + strings.Repeat("0a", 32), nil, false},
		{"docs/example.md", nil, false},
	} {
		var ids []string
		for _, e := range evidenceCommits([]string{c.ref}) {
			ids = append(ids, e.Commit)
			if e.linked != c.link {
				t.Errorf("%q: linked %v", c.ref, e.linked)
			}
		}
		if !reflect.DeepEqual(ids, c.want) {
			t.Errorf("%q: %v, want %v", c.ref, ids, c.want)
		}
	}
	got := evidenceCommits([]string{"https://git.example.com/example/app/commit/" + full, "commit " + full})
	if len(got) != 1 || got[0].linked {
		t.Fatalf("the same commit named twice: %+v", got)
	}
}

type evidenceLane struct {
	state, repo, head string
	lane              Lane
}

func newEvidenceLane(t *testing.T, perLane bool) evidenceLane {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	x := evidenceLane{state: filepath.Join(dir, "state"), repo: filepath.Join(dir, "repo")}
	os.MkdirAll(x.repo, 0o700)
	runGitT(t, x.repo, "init", "-q", "-b", "main")
	runGitT(t, x.repo, "commit", "-q", "--allow-empty", "-m", "fictional base")
	var wt string
	if perLane {
		wt = perLaneRepository(t, x.state, x.repo, "docs", "lt/docs", "main")
	} else {
		os.MkdirAll(OutDir(x.state, "docs"), 0o700)
		wt = filepath.Join(LaneDir(x.state, "docs"), worktreeName)
		runGitT(t, x.repo, "worktree", "add", "-q", "-b", "lt/docs", "--", wt, "main")
	}
	runGitT(t, wt, "commit", "-q", "--allow-empty", "-m", "fictional lane change")
	x.head = runGitT(t, wt, "rev-parse", "HEAD")
	x.lane = Lane{ID: "docs", Loop: "example-coordinator", Route: "primary", Adapter: "claude", Base: "main", Branch: "lt/docs", Worktree: wt, SpawnedAt: time.Now(), State: Settled, Outcome: "complete"}
	if err := RecordSpawnFacts(context.Background(), x.state, x.lane); err != nil {
		t.Fatal(err)
	}
	return x
}

func (x evidenceLane) handoff(t *testing.T, refs ...string) {
	t.Helper()
	b, err := json.Marshal(map[string]any{"assignment": "docs", "assignmentRevision": 1, "declaredBy": "docs", "declaredAt": "2030-01-02T03:04:05Z",
		"outcome": "complete", "availability": "available", "blocker": "none", "evidenceRefs": refs})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(HandoffPath(x.state, "docs"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (x evidenceLane) want(t *testing.T, commit, result, reason string) {
	t.Helper()
	for _, c := range HandoffCommits(context.Background(), x.state, x.lane) {
		if c.Commit != commit {
			continue
		}
		if c.Result != result || c.Reason != reason {
			t.Errorf("%s: %s %q, want %s %q", commit, c.Result, c.Reason, result, reason)
		}
		if text := c.Describe(); strings.HasSuffix(text, "()") || !strings.Contains(text, commit) {
			t.Errorf("text %q", text)
		}
		return
	}
	t.Errorf("%s was not looked up", commit)
}

func TestHandoffCommitsAreLookedUpInTheLanesOwnRepository(t *testing.T) {
	for name, perLane := range map[string]bool{"worktree": false, "lane repository": true} {
		t.Run(name, func(t *testing.T) {
			x := newEvidenceLane(t, perLane)
			tree := runGitT(t, x.lane.Worktree, "rev-parse", "HEAD^{tree}")
			link := "https://git.example.com/example/app/commit/"
			x.handoff(t, x.head, "commit "+x.head[:12], "commit "+absentCommit, "commit "+tree, link+"fedcba9876543210fedcba9876543210fedcba98", "https://git.example.com/example/app/pull/12")
			repo, own := snapshotTree(t, x.repo), snapshotTree(t, LaneDir(x.state, "docs"))
			x.want(t, x.head, EvidenceFound, "")
			x.want(t, x.head[:12], EvidenceFound, "")
			x.want(t, absentCommit, EvidenceNotFound, "")
			x.want(t, tree, EvidenceNotFound, "")
			x.want(t, "fedcba9876543210fedcba9876543210fedcba98", EvidenceCouldNotCheck, EvidenceReasonLink)
			if !equalTrees(repo, snapshotTree(t, x.repo)) || !equalTrees(own, snapshotTree(t, LaneDir(x.state, "docs"))) {
				t.Error("looking up a commit changed a file")
			}
			if h := readHandoff(x.state, "docs"); !h.Valid || h.Outcome != "complete" {
				t.Errorf("an absent commit changed the handoff's reading: %+v", h)
			}
		})
	}
}

func TestACommitThatCannotBeCheckedIsNeitherFoundNorAbsent(t *testing.T) {
	for _, c := range []struct {
		name, reason string
		perLane      bool
		breakIt      func(*testing.T, *evidenceLane)
	}{
		{"worktree gone", ReasonWorktreeMissing, false, func(t *testing.T, x *evidenceLane) { os.RemoveAll(x.lane.Worktree) }},
		{"spawn facts gone", ReasonNotRecordedAtSpawn, false, func(t *testing.T, x *evidenceLane) { os.RemoveAll(RecordsDir(x.state, "docs")) }},
		{"another repository in its place", ReasonGitLinkChanged, false, func(t *testing.T, x *evidenceLane) {
			os.WriteFile(filepath.Join(x.lane.Worktree, ".git"), []byte("gitdir: "+filepath.Join(x.repo, ".git")+"\n"), 0o600)
		}},
		{"repository unreadable", EvidenceReasonGit, true, func(t *testing.T, x *evidenceLane) {
			os.Remove(filepath.Join(LaneDir(x.state, "docs"), "git", "HEAD"))
		}},
		{"out of time", EvidenceReasonTimeout, false, func(t *testing.T, x *evidenceLane) {
			prev := evidenceBudget
			evidenceBudget = time.Nanosecond
			t.Cleanup(func() { evidenceBudget = prev })
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := newEvidenceLane(t, c.perLane)
			x.handoff(t, x.head, absentCommit)
			c.breakIt(t, &x)
			x.want(t, x.head, EvidenceCouldNotCheck, c.reason)
			x.want(t, absentCommit, EvidenceCouldNotCheck, c.reason)
		})
	}
	t.Run("borrowed objects missing", func(t *testing.T) {
		x := newEvidenceLane(t, true)
		x.handoff(t, x.head, absentCommit)
		if err := os.Rename(x.repo, x.repo+"-moved"); err != nil {
			t.Fatal(err)
		}
		x.want(t, x.head, EvidenceFound, "")
		x.want(t, absentCommit, EvidenceCouldNotCheck, EvidenceReasonGit)
	})
	t.Run("a branch named like the commit", func(t *testing.T) {
		x := newEvidenceLane(t, false)
		runGitT(t, x.repo, "branch", "0123abc", "main")
		x.handoff(t, "commit 0123abc")
		x.want(t, "0123abc", EvidenceCouldNotCheck, EvidenceReasonAmbiguous)
	})
}

func TestHandoffCommitsNeedAFinishedLaneAndAValidHandoff(t *testing.T) {
	x := newEvidenceLane(t, false)
	if got := HandoffCommits(context.Background(), x.state, x.lane); got != nil {
		t.Errorf("no handoff: %+v", got)
	}
	x.handoff(t, x.head)
	x.lane.State = Running
	if got := HandoffCommits(context.Background(), x.state, x.lane); got != nil {
		t.Errorf("a running lane: %+v", got)
	}
}

func TestLookingUpACommitRunsNothingTheLaneConfigured(t *testing.T) {
	x := newEvidenceLane(t, true)
	marker, script := filepath.Join(x.state, "ran"), filepath.Join(x.state, "hostile")
	os.WriteFile(script, []byte("#!/bin/sh\ntouch "+marker+"\nexit 1\n"), 0o700)
	for _, kv := range [][2]string{{"core.fsmonitor", script}, {"core.sshCommand", script}, {"core.pager", script}, {"core.hooksPath", x.state},
		{"extensions.partialClone", "origin"}, {"remote.origin.promisor", "true"}, {"remote.origin.url", "ext::" + script}, {"protocol.ext.allow", "always"}} {
		runGitT(t, x.lane.Worktree, "config", kv[0], kv[1])
	}
	x.handoff(t, x.head, absentCommit)
	x.want(t, x.head, EvidenceFound, "")
	for _, c := range HandoffCommits(context.Background(), x.state, x.lane) {
		if c.Commit == absentCommit && c.Result == EvidenceFound {
			t.Errorf("%+v", c)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a program the lane configured ran")
	}
}
