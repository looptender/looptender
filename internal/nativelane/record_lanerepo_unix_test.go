//go:build unix

package nativelane

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func perLaneRepository(t *testing.T, stateDir, repo, id, branch, base string) string {
	t.Helper()
	lane := LaneDir(stateDir, id)
	if err := os.MkdirAll(OutDir(stateDir, id), 0o700); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(lane, worktreeName)
	template := filepath.Join(t.TempDir(), "template")
	os.MkdirAll(template, 0o700)
	runGitT(t, repo, "clone", "-q", "--shared", "--no-checkout", "--template="+template, "--separate-git-dir", filepath.Join(lane, "git"), repo, wt)
	runGitT(t, wt, "config", "remote.origin.url", "https://example-user:example-token@git.example.com/example/app.git")
	runGitT(t, wt, "switch", "-q", "-c", branch, base)
	return wt
}

func settleOne(t *testing.T, stateDir string, l Lane) map[string]any {
	t.Helper()
	settled := time.Now()
	l.State, l.Outcome, l.SettledAt = Settled, "complete", &settled
	if err := update(stateDir, func(f *File) (bool, error) { f.Lanes = []Lane{l}; return true, nil }); err != nil {
		t.Fatal(err)
	}
	s, err := Settle(context.Background(), stateDir, noRoutes, settled, true)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := s.Records[l.ID]
	if !ok {
		t.Fatalf("no record: %+v", s)
	}
	var rec map[string]any
	if err := json.Unmarshal(r.Publishable, &rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestARecordReadsAPerLaneRepository(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(dir, "repo")
	os.MkdirAll(repo, 0o700)
	runGitT(t, repo, "init", "-q", "-b", "main")
	runGitT(t, repo, "commit", "-q", "--allow-empty", "-m", "fictional base")
	runGitT(t, repo, "remote", "add", "origin", "https://git.example.com/example/person.git")
	base := runGitT(t, repo, "rev-parse", "HEAD")
	repoFiles := snapshotTree(t, filepath.Join(repo, ".git"))

	state := filepath.Join(dir, "state")
	wt := perLaneRepository(t, state, repo, "docs", "lt/docs", base)
	l := Lane{ID: "docs", Loop: "example-coordinator", Route: "primary", Adapter: "codex", Base: "main", Branch: "lt/docs", Worktree: wt,
		SpawnedAt: time.Now(), State: Running}
	if err := update(state, func(f *File) (bool, error) { f.Lanes = []Lane{l}; return true, nil }); err != nil {
		t.Fatal(err)
	}
	if err := RecordSpawnFacts(context.Background(), state, l); err != nil {
		t.Fatal(err)
	}
	sp, reason := readSpawnFacts(state, "docs")
	gitDir := filepath.Join(LaneDir(state, "docs"), "git")
	if reason != "" || sp.BaseCommit != base || sp.GitDir != gitDir || sp.CommonDir != gitDir {
		t.Fatalf("spawn facts %+v %q, want git and common dir %s", sp, reason, gitDir)
	}
	if sp.RemoteURL != "https://git.example.com/example/app.git" || sp.RemoteSha256 == "" {
		t.Fatalf("remote is not the lane repository's own, without its credential: %+v", sp)
	}

	os.WriteFile(filepath.Join(wt, "b"), []byte("b"), 0o600)
	runGitT(t, wt, "add", "b")
	runGitT(t, wt, "commit", "-q", "-m", "fictional lane change")
	head := runGitT(t, wt, "rev-parse", "HEAD")
	runGitT(t, wt, "pack-refs", "--all")
	other := filepath.Join(dir, "other")
	os.MkdirAll(filepath.Join(other, "refs", "heads", "lt"), 0o700)
	os.WriteFile(filepath.Join(other, "refs", "heads", "lt", "docs"), []byte(base+"\n"), 0o600)
	os.WriteFile(filepath.Join(gitDir, "commondir"), []byte(other+"\n"), 0o600)

	rec := settleOne(t, state, l)
	h, _ := rec["head"].(map[string]any)
	if h["commit"] != head || h["onSpawnedBranch"] != true {
		t.Fatalf("head %v, want %s on the spawned branch: %v", h, head, rec)
	}
	if !equalTrees(repoFiles, snapshotTree(t, filepath.Join(repo, ".git"))) {
		t.Fatal("the person's repository changed")
	}
	if b, _ := os.ReadFile(filepath.Join(RecordsDir(state, "docs"), spawnFactsName)); strings.Contains(string(b), "example-token") {
		t.Fatalf("spawn facts hold a credential: %s", b)
	}
}

func TestAPerLaneRepositoryReplacedAfterSpawnIsNotRead(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(dir, "repo")
	os.MkdirAll(repo, 0o700)
	runGitT(t, repo, "init", "-q", "-b", "main")
	runGitT(t, repo, "commit", "-q", "--allow-empty", "-m", "fictional base")
	base := runGitT(t, repo, "rev-parse", "HEAD")
	state := filepath.Join(dir, "state")
	wt := perLaneRepository(t, state, repo, "docs", "lt/docs", base)
	l := Lane{ID: "docs", Loop: "example-coordinator", Route: "primary", Adapter: "codex", Base: "main", Branch: "lt/docs", Worktree: wt,
		SpawnedAt: time.Now(), State: Running}
	update(state, func(f *File) (bool, error) { f.Lanes = []Lane{l}; return true, nil })
	if err := RecordSpawnFacts(context.Background(), state, l); err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(dir, "elsewhere")
	runGitT(t, repo, "clone", "-q", "--bare", repo, elsewhere)
	os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+elsewhere+"\n"), 0o600)
	rec := settleOne(t, state, l)
	if reasons, _ := rec["nullReasons"].(map[string]any); reasons["head.commit"] != ReasonGitLinkChanged {
		t.Fatalf("replaced link: %v", rec)
	}
}

func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if fi.Mode().IsRegular() {
			b, _ := os.ReadFile(p)
			out[rel] = string(b)
		} else {
			out[rel] = fi.Mode().Type().String()
		}
		return nil
	})
	return out
}

func equalTrees(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestABranchBehindALinkedRefFolderIsNotRead(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	git := t.TempDir()
	os.WriteFile(filepath.Join(git, "HEAD"), []byte("ref: refs/heads/lt/docs\n"), 0o600)
	os.MkdirAll(filepath.Join(git, "refs", "heads", "lt"), 0o700)
	os.WriteFile(filepath.Join(git, "refs", "heads", "lt", "docs"), []byte(sha+"\n"), 0o600)
	if commit, branch, reason := readHead(git, git); commit != sha || branch != "lt/docs" || reason != "" {
		t.Fatalf("plain folders: %q %q %q", commit, branch, reason)
	}
	other := t.TempDir()
	os.WriteFile(filepath.Join(other, "docs"), []byte(sha+"\n"), 0o600)
	os.RemoveAll(filepath.Join(git, "refs", "heads", "lt"))
	if err := os.Symlink(other, filepath.Join(git, "refs", "heads", "lt")); err != nil {
		t.Fatal(err)
	}
	if commit, _, reason := readHead(git, git); commit != "" || reason != ReasonRefUnreadable {
		t.Fatalf("a linked ref folder was followed: %q %q", commit, reason)
	}
	os.Remove(filepath.Join(git, "refs", "heads", "lt"))
	os.WriteFile(filepath.Join(git, "packed-refs"), []byte(sha+" refs/heads/lt/docs\n"), 0o600)
	if commit, _, reason := readHead(git, git); commit != sha || reason != "" {
		t.Fatalf("a packed ref with no loose folder: %q %q", commit, reason)
	}
}
