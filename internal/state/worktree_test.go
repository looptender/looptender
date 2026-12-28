package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestFingerprintSkipsRegisteredWorktreeMissingFromDisk(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := filepath.Join(t.TempDir(), "project")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\n"), 0o644)
	run("add", "a.txt")
	run("commit", "-q", "-m", "init")
	repos := []string{repo}
	fp := func() string {
		t.Helper()
		f, err := Fingerprint(repos)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	base := fp()
	if MissingWorktrees(base) != 0 {
		t.Fatal(base)
	}

	kept := filepath.Join(t.TempDir(), "kept")
	gone := filepath.Join(t.TempDir(), "gone")
	run("worktree", "add", "-q", "-b", "kept", kept)
	run("worktree", "add", "-q", "-b", "gone", gone)
	both := fp()
	if both == base || !SameProgress(base, both) {
		t.Fatal("registering worktrees counted as progress")
	}
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	withMissing, err := Fingerprint(repos)
	if err != nil {
		t.Fatalf("a prunable registered worktree failed the fingerprint: %v", err)
	}
	if MissingWorktrees(withMissing) != 1 || !SameProgress(both, withMissing) || !SameProgress(withMissing, both) {
		t.Fatalf("missing=%d", MissingWorktrees(withMissing))
	}
	os.WriteFile(filepath.Join(kept, "a.txt"), []byte("one\ntwo\n"), 0o644)
	changed := fp()
	if SameProgress(withMissing, changed) || SameProgress(both, changed) {
		t.Fatal("progress in a remaining worktree was lost")
	}
	run("worktree", "prune")
	pruned := fp()
	if !SameProgress(changed, pruned) || MissingWorktrees(pruned) != 0 {
		t.Fatal("prune counted as progress or left a missing worktree")
	}
	run("worktree", "add", "-q", "-B", "gone", gone)
	returned := fp()
	if !SameProgress(pruned, returned) || !SameProgress(changed, returned) {
		t.Fatal("a returning worktree counted as progress")
	}
	os.WriteFile(filepath.Join(gone, "a.txt"), []byte("changed\n"), 0o644)
	if SameProgress(returned, fp()) {
		t.Fatal("a change in the returned worktree was not progress")
	}

	before := fp()
	fresh := filepath.Join(t.TempDir(), "fresh")
	run("worktree", "add", "-q", "--detach", fresh, "HEAD")
	if !SameProgress(before, fp()) {
		t.Fatal("a fresh checkout of an existing commit counted as progress")
	}
	run("worktree", "remove", "--force", fresh)
	worked := filepath.Join(t.TempDir(), "worked")
	run("worktree", "add", "-q", "-b", "worked", worked)
	os.WriteFile(filepath.Join(worked, "b.txt"), []byte("new\n"), 0o644)
	later := exec.Command("git", "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-a", "--allow-empty", "-m", "work")
	later.Dir = worked
	later.Env = append(os.Environ(), "GIT_COMMITTER_DATE=2038-01-01T00:00:00Z", "GIT_AUTHOR_DATE=2038-01-01T00:00:00Z")
	if out, err := later.CombinedOutput(); err != nil {
		t.Fatalf("commit: %v\n%s", err, out)
	}
	if SameProgress(before, fp()) {
		t.Fatal("a commit in a newly registered worktree was not progress on its first observation")
	}
	run("worktree", "remove", "--force", worked)
	edited := filepath.Join(t.TempDir(), "edited")
	run("worktree", "add", "-q", "--detach", edited, "HEAD")
	os.WriteFile(filepath.Join(edited, "a.txt"), []byte("uncommitted\n"), 0o644)
	if SameProgress(before, fp()) {
		t.Fatal("uncommitted work in a newly registered worktree was not progress")
	}
	run("worktree", "remove", "--force", edited)

	legacy := "5f70bf18a086007016e948b04aed3b82103a36bea41755b6cddfaf10ace3c6ef"
	previousFormat := "kg2|m=0|aaaaaaaaaaaaaaaa=1111"
	if !SameProgress(previousFormat, both) || !SameProgress(both, previousFormat) || MissingWorktrees(previousFormat) != 0 {
		t.Fatal("the previous structured format was compared instead of adopted")
	}
	if !SameProgress(legacy, both) || !SameProgress(both, legacy) || !SameProgress("same", "same") || SameProgress("same", "changed") || MissingWorktrees(legacy) != 0 {
		t.Fatal("format change or unstructured comparison is wrong")
	}

	locked := filepath.Join(t.TempDir(), "locked")
	run("worktree", "add", "-q", "-b", "locked", locked)
	run("worktree", "lock", locked)
	if err := os.RemoveAll(locked); err != nil {
		t.Fatal(err)
	}
	_, err = Fingerprint(repos)
	if err == nil {
		t.Fatal("a locked worktree on a vanished volume was dropped")
	}
	assertGitProgressError(t, err, GitWorktreeUnreadable, placeIn(t, repo, locked), locked)
	run("worktree", "unlock", locked)
	if f := fp(); MissingWorktrees(f) != 1 {
		t.Fatal("an unlocked missing worktree is prunable")
	}
	run("worktree", "prune")

	if err := os.RemoveAll(filepath.Join(kept, ".git")); err != nil {
		t.Fatal(err)
	}
	_, err = Fingerprint(repos)
	if err == nil {
		t.Fatal("an unreadable worktree was treated as absent")
	}
	assertGitProgressError(t, err, GitWorktreePrunablePresent, placeIn(t, repo, kept), kept)
	if u := ProgressUnavailableOf(err); u == nil || !strings.Contains(u.Fix, "git worktree prune") {
		t.Fatalf("fix: %+v", u)
	}
	run("worktree", "prune")
	fp()
	absent := filepath.Join(t.TempDir(), "absent")
	_, err = Fingerprint([]string{repo, absent})
	if err == nil {
		t.Fatal("a missing repository produced a fingerprint")
	}
	assertGitProgressError(t, err, GitRepositoryUnreadable, 0, absent)
	if g := new(GitProgressError); !errors.As(err, &g) || g.Repository != 2 || g.Repositories != 2 || !strings.Contains(g.Sentence(), "repository 2 of 2") {
		t.Fatalf("repository position: %+v", g)
	}
}

func placeIn(t *testing.T, repo, tree string) int {
	t.Helper()
	out, err := exec.Command("git", "-C", repo, "worktree", "list", "--porcelain").Output()
	if err != nil {
		t.Fatal(err)
	}
	parent, _ := filepath.EvalSymlinks(filepath.Dir(tree))
	want := filepath.Join(parent, filepath.Base(tree))
	for i, entry := range strings.Split(strings.TrimSpace(string(out)), "\n\n") {
		path := filepath.FromSlash(strings.TrimPrefix(strings.SplitN(entry, "\n", 2)[0], "worktree "))
		if path == tree || path == want {
			return i + 1
		}
	}
	t.Fatalf("%s is not listed", tree)
	return 0
}

func assertGitProgressError(t *testing.T, err error, code string, worktree int, path string) {
	t.Helper()
	var g *GitProgressError
	if !errors.As(err, &g) || g.Code != code || g.Worktree != worktree {
		t.Fatalf("want %s at worktree %d, got %#v (%v)", code, worktree, g, err)
	}
	u := ProgressUnavailableOf(err)
	for _, text := range []string{err.Error(), u.Text, u.Fix} {
		if strings.Contains(text, path) || strings.Contains(text, filepath.Base(path)) || strings.Contains(text, os.TempDir()) {
			t.Fatalf("names a path: %q", text)
		}
	}
}

func TestStatGivesUpWhenItsContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := statWithin(ctx, t.TempDir(), filepath.Join(t.TempDir(), "absent")); err == nil {
		t.Fatal("no error")
	}
	if _, err := git(ctx, t.TempDir(), "status"); !errors.Is(err, context.Canceled) {
		t.Fatalf("git ignored its context: %v", err)
	}
}

func gitRepo(t *testing.T) (string, func(dir string, env []string, args ...string)) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := filepath.Join(t.TempDir(), "project")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(dir string, env []string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com"), env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run(repo, nil, "init", "-q")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\n"), 0o644)
	run(repo, nil, "add", "a.txt")
	run(repo, []string{"GIT_COMMITTER_DATE=2030-01-01T00:00:00Z"}, "commit", "-q", "-m", "init")
	return repo, run
}

func TestReturningWorktreeWithTheNewestCommitIsNotProgress(t *testing.T) {
	repo, run := gitRepo(t)
	ahead := filepath.Join(t.TempDir(), "ahead")
	run(repo, nil, "worktree", "add", "-q", "-b", "ahead", ahead)
	run(ahead, []string{"GIT_COMMITTER_DATE=2031-01-01T00:00:00Z"}, "commit", "-q", "--allow-empty", "-m", "ahead")
	observe := func(saved string) (string, bool) {
		t.Helper()
		f, err := Fingerprint([]string{repo})
		if err != nil {
			t.Fatal(err)
		}
		return Remember(saved, f), SameProgress(saved, f)
	}
	saved, _ := observe("")
	run(repo, nil, "worktree", "remove", "--force", ahead)
	for i := 0; i < 3; i++ {
		var same bool
		if saved, same = observe(saved); !same {
			t.Fatalf("check %d without the worktree counted as progress", i)
		}
	}
	run(repo, nil, "worktree", "add", "-q", ahead, "ahead")
	saved, same := observe(saved)
	if !same {
		t.Fatal("a worktree returning unchanged counted as progress")
	}
	run(ahead, []string{"GIT_COMMITTER_DATE=2032-01-01T00:00:00Z"}, "commit", "-q", "--allow-empty", "-m", "more")
	if _, same := observe(saved); same {
		t.Fatal("a new commit in the returned worktree was not progress")
	}
	if got := Remember("kg3|m=0|n=500|aaaaaaaaaaaaaaaa=100.c.1111", "kg3|m=1|bbbbbbbbbbbbbbbb=300.c.2222"); got != "kg3|m=1|n=500|bbbbbbbbbbbbbbbb=300.c.2222" {
		t.Fatal(got)
	}
	if got := Remember("an older format", "kg3|m=0|aaaaaaaaaaaaaaaa=100.c.1111"); got != "kg3|m=0|aaaaaaaaaaaaaaaa=100.c.1111" {
		t.Fatal(got)
	}
}

func TestFingerprintIgnoresShowSignature(t *testing.T) {
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen not installed")
	}
	repo, run := gitRepo(t)
	key := filepath.Join(t.TempDir(), "fictional-signing-key")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "fixture@example.com", "-f", key).CombinedOutput(); err != nil {
		t.Skipf("ssh-keygen: %v\n%s", err, out)
	}
	signers := filepath.Join(t.TempDir(), "allowed_signers")
	pub, _ := os.ReadFile(key + ".pub")
	os.WriteFile(signers, append([]byte("fixture@example.com "), pub...), 0o600)
	run(repo, nil, "config", "gpg.format", "ssh")
	run(repo, nil, "config", "user.signingkey", key+".pub")
	run(repo, nil, "config", "gpg.ssh.allowedSignersFile", signers)
	sign := exec.Command("git", "commit", "-q", "-S", "--allow-empty", "-m", "signed")
	sign.Dir = repo
	sign.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=fixture@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=fixture@example.com")
	if out, err := sign.CombinedOutput(); err != nil {
		t.Skipf("this git cannot sign with an SSH key: %v\n%s", err, out)
	}
	before, err := Fingerprint([]string{repo})
	if err != nil {
		t.Fatal(err)
	}
	run(repo, nil, "config", "log.showSignature", "true")
	shown, err := exec.Command("git", "-C", repo, "log", "-1", "--format=%H %ct").Output()
	if err != nil || len(strings.Split(strings.TrimSpace(string(shown)), "\n")) < 2 {
		t.Skipf("this git does not print a signature line here: %q %v", shown, err)
	}
	after, err := Fingerprint([]string{repo})
	if err != nil {
		t.Fatalf("log.showSignature broke the fingerprint: %v", err)
	}
	if after != before {
		t.Fatal("log.showSignature changed the fingerprint")
	}
}

func TestFingerprintContext(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo, _ := gitRepo(t)
	want, err := Fingerprint([]string{repo})
	if err != nil {
		t.Fatal(err)
	}
	got, err := FingerprintContext(context.Background(), []string{repo})
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := FingerprintContext(ctx, []string{repo}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context returned %v, want context.Canceled", err)
	}
}

func worktreesRepo(t *testing.T, n int) string {
	t.Helper()
	repo, run := gitRepo(t)
	for i := 0; i < n; i++ {
		run(repo, nil, "worktree", "add", "-q", filepath.Join(filepath.Dir(repo), fmt.Sprintf("lane-%d", i)))
	}
	return repo
}

func swapTreeDigest(t *testing.T, workers int, read func(context.Context, string) (string, error)) {
	t.Helper()
	oldRead, oldWorkers := readTreeDigest, fingerprintWorkers
	readTreeDigest, fingerprintWorkers = read, workers
	t.Cleanup(func() { readTreeDigest, fingerprintWorkers = oldRead, oldWorkers })
}

func TestFingerprintReadsWorktreesAFewAtATime(t *testing.T) {
	repo := worktreesRepo(t, 5)
	swapTreeDigest(t, 1, treeDigest)
	want, err := Fingerprint([]string{repo})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	inFlight, most := 0, 0
	swapTreeDigest(t, 3, func(ctx context.Context, tree string) (string, error) {
		mu.Lock()
		inFlight++
		if inFlight > most {
			most = inFlight
		}
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		inFlight--
		mu.Unlock()
		return treeDigest(ctx, tree)
	})
	got, err := Fingerprint([]string{repo})
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("concurrent fingerprint %q, in order %q", got, want)
	}
	if most < 2 || most > 3 {
		t.Fatalf("at most %d worktrees read at once, want 2 or 3 with 3 workers", most)
	}
}

func TestFingerprintNamesTheFirstUnreadWorktreeInListOrder(t *testing.T) {
	repo := worktreesRepo(t, 4)
	slow, fast := filepath.Join(filepath.Dir(repo), "lane-1"), filepath.Join(filepath.Dir(repo), "lane-3")
	swapTreeDigest(t, 4, func(ctx context.Context, tree string) (string, error) {
		switch filepath.Base(tree) {
		case filepath.Base(slow):
			time.Sleep(50 * time.Millisecond)
			return "", errors.New("example failure")
		case filepath.Base(fast):
			return "", errors.New("example failure")
		}
		return treeDigest(ctx, tree)
	})
	_, err := Fingerprint([]string{repo})
	assertGitProgressError(t, err, GitWorktreeCommandFailed, placeIn(t, repo, slow), slow)
}

func TestFingerprintTimeoutSaysReadingDidNotFinish(t *testing.T) {
	repo := worktreesRepo(t, 3)
	stuck := filepath.Join(filepath.Dir(repo), "lane-1")
	listBeforeTheShortLimit(t, repo)
	trees, err := Worktrees(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	digests := map[string]string{}
	for _, tree := range trees {
		if digests[tree], err = treeDigest(context.Background(), tree); err != nil {
			t.Fatal(err)
		}
	}
	swapTreeDigest(t, 1, func(ctx context.Context, tree string) (string, error) {
		if filepath.Base(tree) == filepath.Base(stuck) {
			<-ctx.Done()
			return "", ctx.Err()
		}
		return digests[tree], nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err = FingerprintContext(ctx, []string{repo})
	place := placeIn(t, repo, stuck)
	assertGitProgressError(t, err, GitReadingUnfinished, place, stuck)
	u := ProgressUnavailableOf(err)
	wantText := fmt.Sprintf("Git did not finish reading the repository's worktrees in time (it had reached worktree %d of `git worktree list`)", place)
	if u.Text != wantText {
		t.Errorf("text %q, want %q", u.Text, wantText)
	}
	if !strings.Contains(u.Fix, "at most a minute to read every worktree") {
		t.Errorf("fix %q", u.Fix)
	}
}

func TestFingerprintNamesAWorktreeWhoseOwnGitTimedOut(t *testing.T) {
	repo := worktreesRepo(t, 3)
	hung := filepath.Join(filepath.Dir(repo), "lane-1")
	swapTreeDigest(t, 4, func(ctx context.Context, tree string) (string, error) {
		if filepath.Base(tree) == filepath.Base(hung) {
			return "", fmt.Errorf("git log: %w", context.DeadlineExceeded)
		}
		return treeDigest(ctx, tree)
	})
	_, err := Fingerprint([]string{repo})
	place := placeIn(t, repo, hung)
	assertGitProgressError(t, err, GitTimedOut, place, hung)
	u := ProgressUnavailableOf(err)
	wantText := fmt.Sprintf("worktree %d of `git worktree list` in the repository did not answer Git in time", place)
	if u.Text != wantText {
		t.Errorf("text %q, want %q", u.Text, wantText)
	}
	if !strings.Contains(u.Fix, "one worktree 20 seconds, plus up to 3 for git to exit") {
		t.Errorf("fix %q", u.Fix)
	}
}
