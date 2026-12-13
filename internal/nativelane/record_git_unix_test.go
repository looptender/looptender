//go:build unix

package nativelane

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func runGitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	cmd.Env = append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_AUTHOR_NAME=Example", "GIT_AUTHOR_EMAIL=lane@example.com", "GIT_COMMITTER_NAME=Example", "GIT_COMMITTER_EMAIL=lane@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestHostileRepositoryConfigRunsNothingAndReadsNothingElse(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	os.MkdirAll(repo, 0o700)
	runGitT(t, repo, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600)
	runGitT(t, repo, "add", "a")
	runGitT(t, repo, "commit", "-q", "-m", "fictional base")
	base := runGitT(t, repo, "rev-parse", "HEAD")
	other := filepath.Join(dir, "other")
	os.MkdirAll(other, 0o700)
	runGitT(t, other, "init", "-q", "-b", "main")
	runGitT(t, other, "commit", "-q", "--allow-empty", "-m", "another repository")

	wt := filepath.Join(LaneDir(dir, "docs"), "worktree")
	os.MkdirAll(OutDir(dir, "docs"), 0o700)
	runGitT(t, repo, "worktree", "add", "-q", "-b", "lt/docs", "--", wt, "main")
	runGitT(t, repo, "remote", "add", "origin", "https://example-user:example-token@git.example.com/example/app.git")

	marker := filepath.Join(dir, "ran")
	script := filepath.Join(dir, "hostile")
	os.WriteFile(script, []byte("#!/bin/sh\ntouch "+marker+"\nexit 1\n"), 0o700)
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, kv := range [][2]string{
		{"log.showSignature", "true"}, {"gpg.program", script}, {"core.fsmonitor", script},
		{"extensions.partialClone", "origin"}, {"remote.origin.promisor", "true"}, {"protocol.ext.allow", "always"},
		{"core.hooksPath", dir},
	} {
		runGitT(t, repo, "config", kv[0], kv[1])
	}
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_CONFIG_PARAMETERS", "'core.fsmonitor'='"+script+"'")
	trace := filepath.Join(dir, "git-trace")
	t.Setenv("GIT_TRACE", trace)

	start := time.Now()
	l := Lane{ID: "docs", Loop: "example-coordinator", Route: "primary", Adapter: "claude", Base: "main", Branch: "lt/docs", Worktree: wt,
		SpawnedAt: start, State: Running}
	if err := update(dir, func(f *File) (bool, error) { f.Lanes = []Lane{l}; return true, nil }); err != nil {
		t.Fatal(err)
	}
	runGitT(t, repo, "config", "include.path", fifo)
	os.Remove(marker)
	if err := RecordSpawnFacts(context.Background(), dir, l); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a program named by the repository's configuration ran at spawn")
	}
	os.WriteFile(filepath.Join(repo, ".git", "config"), []byte(strings.ReplaceAll(readString(t, filepath.Join(repo, ".git", "config")), "path = "+fifo, "")), 0o600)
	sp, reason := readSpawnFacts(dir, "docs")
	if reason != "" || sp.BaseCommit != base || sp.RemoteURL != "https://git.example.com/example/app.git" || sp.RemoteSha256 == "" {
		t.Fatalf("spawn facts %+v %q", sp, reason)
	}
	if _, err := os.Stat(trace); err == nil {
		t.Fatal("an inherited GIT_TRACE reached the spawn read")
	}
	if b, _ := os.ReadFile(filepath.Join(RecordsDir(dir, "docs"), spawnFactsName)); strings.Contains(string(b), "example-token") {
		t.Fatalf("spawn facts hold a credential: %s", b)
	}

	os.WriteFile(filepath.Join(wt, "b"), []byte("b"), 0o600)
	runGitT(t, wt, "add", "b")
	runGitT(t, wt, "commit", "-q", "-m", "fictional lane change")
	head := runGitT(t, wt, "rev-parse", "HEAD")
	runGitT(t, repo, "config", "remote.origin.url", "ext::sh -c touch% "+marker)

	settled := time.Now()
	l.State, l.Outcome, l.SettledAt = Settled, "complete", &settled
	if err := update(dir, func(f *File) (bool, error) { f.Lanes = []Lane{l}; return true, nil }); err != nil {
		t.Fatal(err)
	}
	os.Remove(marker)
	s, err := Settle(context.Background(), dir, noRoutes, settled, true)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 20*time.Second {
		t.Errorf("took %v", time.Since(start))
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a program named by the repository's configuration ran")
	}
	r, ok := s.Records["docs"]
	if !ok {
		t.Fatalf("no record: %+v", s)
	}
	var rec struct {
		Base struct{ Commit string }
		Head struct {
			Commit          string
			OnSpawnedBranch bool
		}
	}
	json.Unmarshal(r.Publishable, &rec)
	if rec.Base.Commit != base || rec.Head.Commit != head || !rec.Head.OnSpawnedBranch {
		t.Fatalf("record %s", r.Publishable)
	}

	dir2 := t.TempDir()
	wt2 := filepath.Join(LaneDir(dir2, "docs"), "worktree")
	os.MkdirAll(OutDir(dir2, "docs"), 0o700)
	t.Setenv("GIT_DIR", "")
	runGitT(t, repo, "worktree", "add", "-q", "-b", "lt/docs2", "--", wt2, "main")
	l2 := l
	l2.Worktree, l2.Branch, l2.State, l2.SettledAt = wt2, "lt/docs2", Running, nil
	if err := update(dir2, func(f *File) (bool, error) { f.Lanes = []Lane{l2}; return true, nil }); err != nil {
		t.Fatal(err)
	}
	if err := RecordSpawnFacts(context.Background(), dir2, l2); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(wt2, ".git"))
	runGitT(t, wt2, "init", "-q", "-b", "lt/docs2")
	runGitT(t, wt2, "config", "log.showSignature", "true")
	runGitT(t, wt2, "config", "gpg.program", script)
	runGitT(t, wt2, "commit", "-q", "--allow-empty", "-m", "a repository the lane made")
	l2.State, l2.Outcome, l2.SettledAt = Settled, "complete", &settled
	update(dir2, func(f *File) (bool, error) { f.Lanes = []Lane{l2}; return true, nil })
	os.Remove(marker)
	s2, err := Settle(context.Background(), dir2, noRoutes, settled, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a program named by the lane's own repository ran")
	}
	var rec2 map[string]any
	json.Unmarshal(s2.Records["docs"].Publishable, &rec2)
	if reasons, _ := rec2["nullReasons"].(map[string]any); reasons["head.commit"] != ReasonGitLinkChanged {
		t.Fatalf("replaced worktree: %s", s2.Records["docs"].Publishable)
	}
}

func readString(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
