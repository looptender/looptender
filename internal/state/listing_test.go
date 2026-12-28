package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func swapListPhase(t *testing.T, d time.Duration) {
	t.Helper()
	old := listPhase
	listPhase = d
	t.Cleanup(func() { listPhase = old })
}

func blockingListing(hang *atomic.Bool, calls *atomic.Int32) func(context.Context, string) ([]listedTree, error) {
	return func(ctx context.Context, r string) ([]listedTree, error) {
		calls.Add(1)
		if hang.Load() {
			<-ctx.Done()
			return nil, gitFailure(GitRepositoryUnreadable, 0, ctx.Err())
		}
		return listWorktrees(ctx, r)
	}
}

func TestSixHungListingsCompleteFromTheirRecordsAndBackOff(t *testing.T) {
	var repos []string
	for i := 0; i < 6; i++ {
		repos = append(repos, worktreesRepo(t, 1))
	}
	var hang atomic.Bool
	var calls atomic.Int32
	var lastEnded atomic.Int64
	start := time.Now()
	list := blockingListing(&hang, &calls)
	swapListing(t, func(ctx context.Context, r string) ([]listedTree, error) {
		defer func() { lastEnded.Store(int64(time.Since(start))) }()
		return list(ctx, r)
	}, listTimeout)
	first, err := ReadProgress(context.Background(), repos, ReadPlan{})
	if err != nil || len(first.Lists) != 6 {
		t.Fatalf("%v %+v", err, first.Lists)
	}
	rec := NextUnread(nil, first.Unread, time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC))
	rec.Lists = first.Lists
	hang.Store(true)
	swapListPhase(t, 200*time.Millisecond)
	var listings []int32
	for check := 0; check < 9; check++ {
		calls.Store(0)
		began := time.Since(start)
		r, err := ReadProgress(context.Background(), repos, rec.Plan())
		took := time.Duration(lastEnded.Load()) - began
		if err != nil {
			t.Fatalf("check %d: hung listings failed the check despite recorded lists: %v", check, err)
		}
		if took > time.Second {
			t.Fatalf("check %d: six hung listings took %v; they share one listing phase of 200ms", check, took)
		}
		if len(r.FromRecord) != 6 || len(r.Unread) != 0 || r.Fingerprint != first.Fingerprint {
			t.Fatalf("check %d: %+v", check, r)
		}
		listings = append(listings, calls.Load())
		next := NextUnread(&rec, r.Unread, time.Date(2026, 12, 11, 8, check+1, 0, 0, time.UTC))
		next.Lists = r.Lists
		rec = next
	}
	want := []int32{6, 6, 0, 6, 0, 0, 0, 6, 0}
	if fmt.Sprint(listings) != fmt.Sprint(want) {
		t.Fatalf("listings tried %v, want %v", listings, want)
	}
}

func TestABudgetSpentDuringListingUsesTheRecord(t *testing.T) {
	repo := worktreesRepo(t, 1)
	var hang atomic.Bool
	var calls atomic.Int32
	swapListing(t, blockingListing(&hang, &calls), 2*time.Second)
	first, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{})
	if err != nil {
		t.Fatal(err)
	}
	hang.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	r, err := ReadProgress(ctx, []string{repo}, ReadPlan{Lists: first.Lists})
	if err != nil || len(r.FromRecord) != 1 || r.Lists[filepath.Clean(repo)].Timeouts != 1 {
		t.Fatalf("a budget spent during a listing failed the check: %v %+v", err, r)
	}
}

func TestARepositoryWithoutARecordFailsWholeAndTheOthersKeepTheirBackoff(t *testing.T) {
	recorded, fresh := worktreesRepo(t, 1), worktreesRepo(t, 1)
	var hang atomic.Bool
	var calls atomic.Int32
	swapListing(t, blockingListing(&hang, &calls), listTimeout)
	first, err := ReadProgress(context.Background(), []string{recorded}, ReadPlan{})
	if err != nil {
		t.Fatal(err)
	}
	hang.Store(true)
	swapListPhase(t, 200*time.Millisecond)
	r, err := ReadProgress(context.Background(), []string{recorded, fresh}, ReadPlan{Lists: first.Lists})
	var g *GitProgressError
	if !errors.As(err, &g) || g.Code != GitListingTimedOut || g.Repository != 2 {
		t.Fatalf("a repository with no recorded list: %v", err)
	}
	if l := r.Lists[filepath.Clean(recorded)]; l.Timeouts != 1 || l.LeaveOut != 0 || len(l.Trees) == 0 {
		t.Fatalf("the listing timeout of a recorded repository was not returned with the failure: %+v", r.Lists)
	}
}

func TestAWorktreeRemovedDuringAListingOutageIsMissing(t *testing.T) {
	repo := worktreesRepo(t, 2)
	var hang atomic.Bool
	var calls atomic.Int32
	swapListing(t, blockingListing(&hang, &calls), listTimeout)
	first, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(filepath.Dir(repo), "lane-1")); err != nil {
		t.Fatal(err)
	}
	hang.Store(true)
	listTimeout = 200 * time.Millisecond
	r, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{Lists: first.Lists})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Unread) != 0 || MissingWorktrees(r.Fingerprint) != 1 {
		t.Fatalf("a removed worktree from the recorded list: unread %+v, missing %d", r.Unread, MissingWorktrees(r.Fingerprint))
	}
}

func swapGitProcess(t *testing.T) (release func()) {
	t.Helper()
	oldStart, oldWait, oldGrace := startGit, waitGit, gitGrace
	stuck := make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(stuck) }) }
	startGit = func(*exec.Cmd) error { return nil }
	waitGit = func(*exec.Cmd) error {
		<-stuck
		return errors.New("killed")
	}
	gitGrace = 50 * time.Millisecond
	t.Cleanup(func() {
		release()
		startGit, waitGit, gitGrace = oldStart, oldWait, oldGrace
		deadline := time.Now().Add(5 * time.Second)
		for AbandonedGits() != 0 {
			if time.Now().After(deadline) {
				t.Errorf("%d abandoned gits were never released", AbandonedGits())
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	return release
}

func TestAGitThatIgnoresTheKillIsAbandonedAndCapped(t *testing.T) {
	release := swapGitProcess(t)
	root := t.TempDir()
	run := func(dir string) (time.Duration, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		began := time.Now()
		_, err := git(ctx, dir, "status")
		return time.Since(began), err
	}
	took, err := run(filepath.Join(root, "lane-0"))
	if !errors.Is(err, context.DeadlineExceeded) || took > time.Second || AbandonedGits() != 1 {
		t.Fatalf("a git that ignores the kill: %v after %v, %d abandoned", err, took, AbandonedGits())
	}
	took, err = run(filepath.Join(root, "lane-0"))
	if !errors.Is(err, errGitStuck) || took > 10*time.Millisecond {
		t.Fatalf("a second git in a directory whose git has not exited: %v after %v", err, took)
	}
	for i := 1; i < maxAbandonedGit; i++ {
		if _, err := run(filepath.Join(root, fmt.Sprintf("lane-%d", i))); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	}
	if _, err := run(filepath.Join(root, "lane-other")); !errors.Is(err, errGitStuck) || AbandonedGits() != maxAbandonedGit {
		t.Fatalf("past the cap: %v, %d abandoned", err, AbandonedGits())
	}
	release()
	deadline := time.Now().Add(5 * time.Second)
	for AbandonedGits() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if AbandonedGits() != 0 {
		t.Fatalf("%d abandoned gits left after they exited", AbandonedGits())
	}
}

func TestAWorktreeWhoseGitIgnoresTheKillTimesOutWithoutWaiting(t *testing.T) {
	swapGitProcess(t)
	root := t.TempDir()
	tree := filepath.Join(root, "lane-0")
	if err := os.Mkdir(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	swapListing(t, func(context.Context, string) ([]listedTree, error) {
		return []listedTree{{path: tree, place: 2}}, nil
	}, time.Second)
	swapTreeTimeout(t, 100*time.Millisecond)
	began := time.Now()
	r, err := ReadProgress(context.Background(), []string{root}, ReadPlan{})
	if took := time.Since(began); err != nil || took > time.Second {
		t.Fatalf("%v after %v", err, took)
	}
	if len(r.Unread) != 1 || r.Unread[0].Code != GitTimedOut {
		t.Fatalf("%+v", r.Unread)
	}
}
