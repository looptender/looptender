package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func swapTreeTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	old := treeTimeout
	treeTimeout = d
	t.Cleanup(func() { treeTimeout = old })
}

func unreadPlaces(r ProgressRead) map[string]string {
	out := map[string]string{}
	for _, u := range r.Unread {
		out[filepath.Base(u.Path)] = u.Code
	}
	return out
}

func TestOneSlowWorktreeIsUnreadNotAFailedRead(t *testing.T) {
	repo := worktreesRepo(t, 4)
	slow := filepath.Join(filepath.Dir(repo), "lane-1")
	swapTreeTimeout(t, 200*time.Millisecond)
	swapTreeDigest(t, 1, func(ctx context.Context, tree string) (string, error) {
		if filepath.Base(tree) == filepath.Base(slow) {
			<-ctx.Done()
			return "", fmt.Errorf("git status: %w", ctx.Err())
		}
		return treeDigest(ctx, tree)
	})
	if _, err := FingerprintContext(context.Background(), []string{repo}); err == nil {
		t.Fatal("control: the strict fingerprint, which a check used before, did not fail on the slow worktree")
	}
	started := time.Now()
	r, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{})
	if err != nil {
		t.Fatalf("one slow worktree failed the whole read: %v", err)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Fatalf("read took %v", took)
	}
	if got := unreadPlaces(r); len(got) != 1 || got["lane-1"] != GitTimedOut {
		t.Fatalf("unread %v", r.Unread)
	}
	u := r.Unread[0]
	if u.Worktree != placeIn(t, repo, slow) || u.Repository != 1 || u.Repositories != 1 || u.Key != treeKey(u.Path) {
		t.Fatalf("unread %+v", u)
	}
	p, ok := parseFingerprint(r.Fingerprint)
	if !ok || len(p.digests) != 4 {
		t.Fatalf("fingerprint %q holds %d worktrees, want the 4 that answered", r.Fingerprint, len(p.digests))
	}
}

func TestTheCheckBudgetLeavesTheRestUnread(t *testing.T) {
	repo := worktreesRepo(t, 3)
	stuck := filepath.Join(filepath.Dir(repo), "lane-0")
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	swapTreeDigest(t, 1, func(ctx context.Context, tree string) (string, error) {
		if filepath.Base(tree) == filepath.Base(stuck) {
			<-ctx.Done()
			return "", ctx.Err()
		}
		return treeDigest(ctx, tree)
	})
	r, err := ReadProgress(ctx, []string{repo}, ReadPlan{})
	if err != nil {
		t.Fatal(err)
	}
	got := unreadPlaces(r)
	if len(got) != 3 || got["lane-0"] != GitReadingUnfinished || got["lane-1"] != GitReadingUnfinished || got["lane-2"] != GitReadingUnfinished {
		t.Fatalf("unread %v", got)
	}
	for i := 1; i < len(r.Unread); i++ {
		if r.Unread[i-1].Worktree >= r.Unread[i].Worktree {
			t.Fatalf("not in list order: %+v", r.Unread)
		}
	}
}

func TestALeftOutWorktreeIsNotRead(t *testing.T) {
	repo := worktreesRepo(t, 2)
	left := filepath.Join(filepath.Dir(repo), "lane-1")
	first, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{})
	if err != nil || len(first.Unread) != 0 {
		t.Fatal(err, first.Unread)
	}
	trees, err := Worktrees(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	key := ""
	for _, tree := range trees {
		if filepath.Base(tree) == "lane-1" {
			key = treeKey(tree)
		}
	}
	swapTreeDigest(t, 4, func(ctx context.Context, tree string) (string, error) {
		if filepath.Base(tree) == filepath.Base(left) {
			return "", errors.New("read a worktree that backoff leaves out")
		}
		return treeDigest(ctx, tree)
	})
	r, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{LeaveOut: map[string]bool{key: true}})
	if err != nil || len(r.Unread) != 1 || r.Unread[0].Code != GitBackedOff {
		t.Fatal(err, r.Unread)
	}
	if carried := CarryUnread(first.Fingerprint, r.Fingerprint, r.Unread); carried != first.Fingerprint || !SameProgress(first.Fingerprint, carried) {
		t.Fatalf("carried %q, want %q", carried, first.Fingerprint)
	}
}

func TestAPrunableWorktreeIsUnreadAndRepositoryPositionsFollowTheConfiguration(t *testing.T) {
	plain, _ := gitRepo(t)
	repo, run := gitRepo(t)
	stale := filepath.Join(t.TempDir(), "stale")
	run(repo, nil, "worktree", "add", "-q", "-b", "stale", stale)
	if err := os.Remove(filepath.Join(stale, ".git")); err != nil {
		t.Fatal(err)
	}
	repos, want := []string{repo, plain, repo + "/"}, 1
	if repo < plain {
		repos, want = []string{plain, repo, plain + "/"}, 2
	}
	r, err := ReadProgress(context.Background(), repos, ReadPlan{})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Unread) != 1 || r.Unread[0].Code != GitWorktreePrunablePresent || r.Unread[0].Repository != want || r.Unread[0].Repositories != 2 || r.Unread[0].Worktree != 2 {
		t.Fatalf("unread %+v, want repository %d of 2 distinct, as configured", r.Unread, want)
	}
}

func TestCarryUnreadIsNeitherProgressNorItsAbsence(t *testing.T) {
	before := parsed{digests: map[string]string{"a": "100.c.aa", "b": "100.d.bb"}}.String()
	now := parsed{digests: map[string]string{"a": "100.c.aa"}}.String()
	carried := CarryUnread(before, now, []UnreadTree{{Key: "b"}})
	if !SameProgress(before, carried) {
		t.Fatal("an unread worktree counted as progress")
	}
	if p, _ := parseFingerprint(carried); p.digests["b"] != "100.d.bb" {
		t.Fatalf("the unread worktree lost its last digest: %q", carried)
	}
	moved := parsed{digests: map[string]string{"a": "200.c.cc"}}.String()
	if SameProgress(before, CarryUnread(before, moved, []UnreadTree{{Key: "b"}})) {
		t.Fatal("an unread worktree hid progress in another")
	}
	fresh := CarryUnread(before, now, []UnreadTree{{Key: "new"}})
	if p, _ := parseFingerprint(fresh); len(p.digests) != 1 {
		t.Fatalf("a worktree never read was given a digest: %q", fresh)
	}
	if got := CarryUnread("", now, []UnreadTree{{Key: "b"}}); got != now {
		t.Fatalf("no previous fingerprint: %q", got)
	}
}

func TestNextUnreadBacksOffATimingOutWorktree(t *testing.T) {
	at := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	slow := UnreadTree{Key: "k1", Path: "/example/repo/lane-1", Worktree: 2, Code: GitTimedOut}
	off := slow
	off.Code = GitBackedOff
	var r *UnreadRecord
	var leaveOuts []int
	for check := 0; check < 20; check++ {
		read := slow
		if r.Plan().LeaveOut["k1"] {
			read = off
		}
		next := NextUnread(r, []UnreadTree{read}, at.Add(time.Duration(check)*5*time.Minute))
		r = &next
		e := r.Worktrees[0]
		if e.Checks != check+1 || !e.Since.Equal(at) || e.Code != GitTimedOut {
			t.Fatalf("check %d: %+v", check, e)
		}
		leaveOuts = append(leaveOuts, e.LeaveOut)
	}
	want := []int{0, 1, 0, 3, 2, 1, 0, 7, 6, 5, 4, 3, 2, 1, 0, 7, 6, 5, 4, 3}
	if fmt.Sprint(leaveOuts) != fmt.Sprint(want) {
		t.Fatalf("left out %v, want %v", leaveOuts, want)
	}
	if next := NextUnread(r, nil, at.Add(time.Hour)); len(next.Worktrees) != 0 {
		t.Fatalf("a worktree read again is still unread: %+v", next)
	}
	for _, code := range []string{GitReadingUnfinished, GitWorktreeCommandFailed} {
		cut := NextUnread(r, []UnreadTree{{Key: "k1", Code: code}}, at.Add(time.Hour))
		if e := cut.Worktrees[0]; e.LeaveOut != 0 || e.Timeouts != r.Worktrees[0].Timeouts || e.Checks != 21 {
			t.Fatalf("%s: %+v; only a successful read starts the timeouts over", code, e)
		}
		again := NextUnread(&cut, []UnreadTree{{Key: "k1", Code: GitTimedOut}}, at.Add(2*time.Hour))
		if e := again.Worktrees[0]; e.LeaveOut != maxLeaveOut {
			t.Fatalf("%s then a timeout: %+v, want the longest backoff", code, e)
		}
	}
}

func TestUnreadRecordRoundTripsAndRefusesDamage(t *testing.T) {
	dir := t.TempDir()
	if r, err := LoadUnread(dir); r != nil || err != nil {
		t.Fatal(r, err)
	}
	next := NextUnread(nil, []UnreadTree{{Key: "k1", Path: "/example/lane", Worktree: 3, Code: GitTimedOut}}, time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC))
	next.Deferred = 1
	if err := SaveUnread(dir, &next); err != nil {
		t.Fatal(err)
	}
	got, err := LoadUnread(dir)
	if err != nil || got.Deferred != 1 || len(got.Worktrees) != 1 || got.Worktrees[0].Path != "/example/lane" {
		t.Fatal(got, err)
	}
	if err := SaveUnread(dir, &UnreadRecord{Version: 1}); err != nil {
		t.Fatal(err)
	}
	if r, err := LoadUnread(dir); r == nil || err != nil || len(r.Worktrees) != 0 {
		t.Fatal("an empty record was not kept", r, err)
	}
	if err := os.WriteFile(filepath.Join(dir, UnreadName), []byte(`{"version":1,"worktrees":[{"key":"k","checks":0}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadUnread(dir); !errors.Is(err, ErrUnreadRecord) {
		t.Fatalf("damaged record: %v", err)
	}
}

func TestHangingWorktreesBackOffAndNoWorktreeIsStarvedByTheBudget(t *testing.T) {
	repo := worktreesRepo(t, 6)
	hanging := map[string]bool{"lane-0": true, "lane-1": true, "lane-2": true, "lane-3": true}
	swapTreeTimeout(t, 300*time.Millisecond)
	swapTreeDigest(t, 1, func(ctx context.Context, tree string) (string, error) {
		if hanging[filepath.Base(tree)] {
			<-ctx.Done()
			return "", fmt.Errorf("git status: %w", ctx.Err())
		}
		return treeDigest(ctx, tree)
	})
	read, timedOut, backedOff := map[string]int{}, map[string]bool{}, map[string]bool{}
	var rec *UnreadRecord
	at := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	for check := 0; check < 10; check++ {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		r, err := ReadProgress(ctx, []string{repo}, rec.Plan())
		cancel()
		if err != nil {
			t.Fatalf("check %d: %v", check, err)
		}
		unread := map[string]bool{}
		for _, u := range r.Unread {
			unread[u.Key] = true
		}
		trees, err := Worktrees(context.Background(), repo)
		if err != nil {
			t.Fatal(err)
		}
		for _, tree := range trees {
			if !unread[treeKey(tree)] {
				read[filepath.Base(tree)]++
			}
		}
		for _, u := range r.Unread {
			switch u.Code {
			case GitTimedOut:
				timedOut[filepath.Base(u.Path)] = true
			case GitBackedOff:
				backedOff[filepath.Base(u.Path)] = true
			}
		}
		next := NextUnread(rec, r.Unread, at.Add(time.Duration(check)*5*time.Minute))
		next.StartAt = r.NextStart
		rec = &next
	}
	for _, tree := range []string{"lane-4", "lane-5"} {
		if read[tree] == 0 {
			t.Errorf("%s was never read in ten checks: read %v", tree, read)
		}
	}
	if read[filepath.Base(repo)] == 0 {
		t.Errorf("the main worktree was never read: %v", read)
	}
	for tree := range hanging {
		if !timedOut[tree] {
			t.Errorf("%s never counted its own timeout, so backoff never started: timed out %v", tree, timedOut)
		}
	}
	for tree := range hanging {
		if !backedOff[tree] {
			t.Errorf("%s was never backed off: backed off %v", tree, backedOff)
		}
	}
}

func swapStat(t *testing.T, stat func(string) (os.FileInfo, error)) {
	t.Helper()
	old := osStat
	osStat = stat
	t.Cleanup(func() { osStat = old })
}

func waitNoStuckStats(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for StuckStats() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d stuck stats were never released", StuckStats())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestBackoffEscalatesWhenTheBudgetIsTight(t *testing.T) {
	root := t.TempDir()
	var listed []listedTree
	hanging := map[string]bool{}
	for i := 0; i < 130; i++ {
		dir := filepath.Join(root, fmt.Sprintf("lane-%03d", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: /example/admin\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		listed = append(listed, listedTree{path: dir, place: i + 1})
		if i%21 == 7 {
			hanging[dir] = true
		}
	}
	if len(hanging) != 6 {
		t.Fatalf("%d hanging", len(hanging))
	}
	old := listTrees
	listTrees = func(context.Context, string) ([]listedTree, error) { return append([]listedTree{}, listed...), nil }
	t.Cleanup(func() { listTrees = old })
	swapTreeTimeout(t, 150*time.Millisecond)
	var tries atomic.Int64
	swapTreeDigest(t, 4, func(ctx context.Context, tree string) (string, error) {
		if hanging[tree] {
			tries.Add(1)
			<-ctx.Done()
			return "", fmt.Errorf("git status: %w", ctx.Err())
		}
		time.Sleep(4 * time.Millisecond)
		return "100.c.aa", nil
	})
	budget := 300 * time.Millisecond
	longest := map[string]int{}
	var took []time.Duration
	var tried []int64
	var rec *UnreadRecord
	at := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	for check := 0; check < 60; check++ {
		ctx, cancel := context.WithTimeout(context.Background(), budget)
		started := time.Now()
		tries.Store(0)
		r, err := ReadProgress(ctx, []string{root}, rec.Plan())
		took = append(took, time.Since(started))
		tried = append(tried, tries.Load())
		cancel()
		if err != nil {
			t.Fatalf("check %d: %v", check, err)
		}
		next := NextUnread(rec, r.Unread, at.Add(time.Duration(check)*5*time.Minute))
		next.StartAt = r.NextStart
		rec = &next
		for _, e := range rec.Worktrees {
			if hanging[e.Path] {
				longest[e.Path] = max(longest[e.Path], e.LeaveOut)
			}
		}
	}
	for tree := range hanging {
		if longest[tree] != maxLeaveOut {
			t.Errorf("%s: longest backoff %d checks, want %d", filepath.Base(tree), longest[tree], maxLeaveOut)
		}
	}
	mean := func(d []time.Duration) time.Duration {
		var sum time.Duration
		for _, x := range d {
			sum += x
		}
		return sum / time.Duration(len(d))
	}
	if first := mean(took[:3]); first < budget*9/10 {
		t.Fatalf("control: the first checks took %v, so the budget was never tight", first)
	}
	var late int64
	for _, n := range tried[40:] {
		late += n
	}
	if late > 30 {
		t.Fatalf("once backed off, %d reads of hanging worktrees in 20 checks, want about 15 (each once every eighth check)", late)
	}
	if last := mean(took[40:]); last > budget*9/10 {
		t.Fatalf("once backed off, checks still took %v of a %v budget", last, budget)
	}
}

func TestAStuckStatIsNotStartedAgainAndTheirNumberIsCapped(t *testing.T) {
	release := make(chan struct{})
	var mu sync.Mutex
	calls := map[string]int{}
	swapStat(t, func(path string) (os.FileInfo, error) {
		mu.Lock()
		calls[path]++
		mu.Unlock()
		<-release
		return nil, os.ErrNotExist
	})
	t.Cleanup(func() {
		close(release)
		waitNoStuckStats(t)
	})
	look := func(path string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		_, err := statWithin(ctx, path)
		return err
	}
	for i := 0; i < 3; i++ {
		if err := look("/example/hung/lane-1"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("look %d: %v", i, err)
		}
	}
	mu.Lock()
	once := calls["/example/hung/lane-1"]
	mu.Unlock()
	if once != 1 {
		t.Fatalf("a stuck path was looked at %d times", once)
	}
	for i := 0; i < 2*maxStuckStats; i++ {
		if err := look(fmt.Sprintf("/example/hung/lane-%d", i+2)); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	}
	mu.Lock()
	started := len(calls)
	mu.Unlock()
	if started != maxStuckStats || StuckStats() != maxStuckStats {
		t.Fatalf("%d stats started, %d stuck; want the cap of %d", started, StuckStats(), maxStuckStats)
	}
}

func TestAHungLinkedWorktreeDoesNotStopTheListing(t *testing.T) {
	repo := worktreesRepo(t, 3)
	trees, err := Worktrees(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	hung := ""
	for _, tree := range trees {
		if filepath.Base(tree) == "lane-1" {
			hung = tree
		}
	}
	release := make(chan struct{})
	swapStat(t, func(path string) (os.FileInfo, error) {
		if strings.HasPrefix(path, hung) {
			<-release
		}
		return os.Stat(path)
	})
	t.Cleanup(func() {
		close(release)
		waitNoStuckStats(t)
	})
	swapTreeTimeout(t, 300*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, err := ReadProgress(ctx, []string{repo}, ReadPlan{})
	if err != nil {
		t.Fatalf("a hung linked worktree failed the listing: %v", err)
	}
	if len(r.Unread) != 1 || r.Unread[0].Path != hung || r.Unread[0].Code != GitTimedOut || r.Unread[0].Worktree != placeIn(t, repo, hung) {
		t.Fatalf("unread %+v", r.Unread)
	}
	if p, _ := parseFingerprint(r.Fingerprint); len(p.digests) != 3 {
		t.Fatalf("fingerprint %q, want the other three worktrees", r.Fingerprint)
	}
}

func TestTheListingFollowsGitWithoutLookingAtTheWorktrees(t *testing.T) {
	repo := worktreesRepo(t, 4)
	out, err := git(context.Background(), repo, "worktree", "list", "--porcelain")
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, entry := range strings.Split(out, "\n\n") {
		want = append(want, strings.TrimPrefix(strings.SplitN(entry, "\n", 2)[0], "worktree "))
	}
	listed, err := listWorktrees(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tree := range listed {
		got = append(got, filepath.ToSlash(tree.path))
		if tree.place != len(got) {
			t.Fatalf("%s at place %d, want %d", tree.path, tree.place, len(got))
		}
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("listed %v, git lists %v", got, want)
	}
}
