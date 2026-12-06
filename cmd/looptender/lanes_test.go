package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLaneWorktreeVerdict(t *testing.T) {
	head := strings.Repeat("a", 40)
	other := strings.Repeat("b", 40)
	zero, one := 0, 1
	base := inventoryWorktree{Path: "/example/tree", Branch: "example-branch", Head: head, Ahead: &one, Threads: []string{"thr_lane"}}
	idle := map[string]bool{"thr_lane": true}
	merged := map[string][]lanePR{"example-branch": {{Number: 7, State: "MERGED", Head: head}}}
	with := func(f func(w *inventoryWorktree)) inventoryWorktree { w := base; f(&w); return w }
	cases := []struct {
		name    string
		w       inventoryWorktree
		main    bool
		changed *int
		idle    map[string]bool
		prs     map[string][]lanePR
		ok      bool
		reason  string
	}{
		{"merged pull request at its head", base, false, &zero, idle, merged, true, ""},
		{"closed pull request, commit already in the base", with(func(w *inventoryWorktree) { w.Ahead = &zero }), false, &zero, idle, map[string][]lanePR{"example-branch": {{Number: 8, State: "CLOSED", Head: other}}}, true, ""},
		// The unpushed guard: a merged pull request whose head is not this
		// commit, and the commit is not in the base, may hold local work.
		{"commit beyond the pull request's head", base, false, &zero, idle, map[string][]lanePR{"example-branch": {{Number: 7, State: "MERGED", Head: other}}}, false, "possibly unpushed"},
		{"ahead unknown and head differs", with(func(w *inventoryWorktree) { w.Ahead = nil }), false, &zero, idle, map[string][]lanePR{"example-branch": {{Number: 7, State: "MERGED", Head: other}}}, false, "possibly unpushed"},
		{"an open pull request wins", base, false, &zero, idle, map[string][]lanePR{"example-branch": {{Number: 7, State: "MERGED", Head: head}, {Number: 9, State: "OPEN", Head: head}}}, false, "#9 is open"},
		{"untracked or uncommitted files", base, false, &one, idle, merged, false, "1 uncommitted"},
		{"changes not countable", base, false, nil, idle, merged, false, "could not be counted"},
		{"pull requests unknown", base, false, &zero, idle, nil, false, "unavailable"},
		{"no pull request", base, false, &zero, idle, map[string][]lanePR{}, false, "no pull request"},
		{"lane not idle", base, false, &zero, map[string]bool{"thr_lane": false}, merged, false, "not an idle lane"},
		{"a thread that is not a lane", with(func(w *inventoryWorktree) { w.Threads = []string{"thr_lane", "thr_target"} }), false, &zero, idle, merged, false, "not an idle lane"},
		{"main worktree", base, true, &zero, idle, merged, false, "main worktree"},
		{"unattributed", with(func(w *inventoryWorktree) { w.Threads = nil }), false, &zero, idle, merged, false, "no lane"},
		{"locked", with(func(w *inventoryWorktree) { w.Locked = true }), false, &zero, idle, merged, false, "locked"},
		{"prunable", with(func(w *inventoryWorktree) { w.Prunable = true }), false, &zero, idle, merged, false, "missing on disk"},
		{"detached", with(func(w *inventoryWorktree) { w.Detached, w.Branch = true, "" }), false, &zero, idle, merged, false, "detached"},
	}
	for _, c := range cases {
		ok, reason, _ := laneWorktreeVerdict(c.w, c.main, c.changed, c.idle, c.prs)
		if ok != c.ok || !strings.Contains(reason, c.reason) {
			t.Errorf("%s: got %t %q", c.name, ok, reason)
		}
	}
}

type lanesFixture struct {
	*inventoryFixture
	storage string
	headB   string
}

func newLanesFixture(t *testing.T) *lanesFixture {
	t.Helper()
	f := &lanesFixture{inventoryFixture: newInventoryFixture(t, true)}
	f.storage = filepath.Join(f.root, "thread-storage")
	out, err := exec.Command("git", "-C", f.laneB, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	f.headB = strings.TrimSpace(string(out))
	write := func(rel string, n int) {
		p := filepath.Join(f.storage, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, bytes.Repeat([]byte("x"), n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("thr_lane_b/gocache/00/example-d", 1000)
	write("thr_lane_b/npm-cache/index", 24)
	write("thr_lane_b/notes/report.md", 5000) // not a cache
	write("thr_lane_a/gocache/00/example-d", 500)
	write("thr_lane_c/gocache/00/example-d", 300)
	return f
}

// runner answers the fixture's BB queries and one GitHub listing, run in the
// progress repository with prompts and pagers off.
func (f *lanesFixture) runner(t *testing.T, prs string, prErr error) doctorRun {
	bb, _ := f.inventoryFixture.runner(t, `[{"id":"thr_lane_a"},{"id":"thr_lane_b"},{"id":"thr_lane_c"}]`, nil)
	return func(ctx context.Context, cli string, args []string, env map[string]string, workdir string) ([]byte, error) {
		if len(args) > 0 && args[0] == "pr" {
			if cli != "gh" || workdir != f.repo || env["GH_PROMPT_DISABLED"] != "1" || !reflect.DeepEqual(args, []string{"pr", "list", "--state", "all", "--limit", "1001", "--json", "number,state,headRefName,headRefOid"}) {
				t.Fatalf("unexpected GitHub query %s %v %v %s", cli, args, env, workdir)
			}
			return []byte(prs), prErr
		}
		return bb(ctx, cli, args, env, workdir)
	}
}

func (f *lanesFixture) run(t *testing.T, runner doctorRun) (int, laneDiskInventory, string) {
	t.Helper()
	var out, errs bytes.Buffer
	code := lanesCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{"inventory", "-c", f.config, "--json", "--thread-storage", f.storage}, runner, runner)
	var r laneDiskInventory
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatalf("no report (%d): %s %s", code, out.String(), errs.String())
	}
	if strings.Contains(out.String()+errs.String(), "PRIVATE-") {
		t.Fatal("private content exposed")
	}
	return code, r, out.String()
}

func (f *lanesFixture) prs() string {
	return `[{"number":11,"state":"MERGED","headRefName":"example-b","headRefOid":"` + f.headB + `"},{"number":12,"state":"OPEN","headRefName":"example-a","headRefOid":"` + strings.Repeat("c", 40) + `"}]`
}

func TestLanesInventoryListsOnlyMergedIdleLanesAsReclaimable(t *testing.T) {
	f := newLanesFixture(t)
	if err := os.Remove(filepath.Join(f.laneB, "untracked.txt")); err != nil {
		t.Fatal(err)
	}
	before := gitSnapshot(t, f.repo)
	code, r, _ := f.run(t, f.runner(t, f.prs(), nil))
	if code != exitOK || !r.Complete || r.Outcome != "lanes_inventory" || r.StorageRoot != f.storage {
		t.Fatalf("%d %+v", code, r)
	}
	trees := map[string]laneDiskWorktree{}
	for _, w := range r.Worktrees {
		trees[w.Path] = w
	}
	if len(trees) != 2 {
		t.Fatalf("only attributed worktrees are listed: %+v", r.Worktrees)
	}
	b, a := trees[f.laneB], trees[f.laneA]
	if !b.Reclaimable || b.PullRequest == nil || b.PullRequest.Number != 11 || b.Bytes <= 0 || !b.SizeComplete {
		t.Fatalf("lane b tree %+v", b)
	}
	if a.Reclaimable || !strings.Contains(a.Reason, "1 uncommitted") {
		t.Fatalf("lane a tree %+v", a)
	}
	lanes := map[string]laneDiskThread{}
	for _, l := range r.Lanes {
		lanes[l.Thread] = l
	}
	if !lanes["thr_lane_b"].Reclaimable || lanes["thr_lane_a"].Reclaimable || lanes["thr_lane_c"].Reclaimable || !strings.Contains(lanes["thr_lane_c"].Reason, "not in a worktree") {
		t.Fatalf("lanes %+v", lanes)
	}
	var reclaimable []string
	var cacheBytes int64
	for _, c := range r.Caches {
		if strings.Contains(c.Path, "notes") {
			t.Fatalf("notes counted as a cache: %+v", c)
		}
		if c.Reclaimable {
			reclaimable = append(reclaimable, c.Thread+"/"+c.Name)
			cacheBytes += c.Bytes
		}
	}
	if len(r.Caches) != 4 || !reflect.DeepEqual(reclaimable, []string{"thr_lane_b/gocache", "thr_lane_b/npm-cache"}) || cacheBytes <= 0 {
		t.Fatalf("caches %+v", r.Caches)
	}
	var used, freeable int64
	for _, c := range r.Caches {
		used += c.Bytes
		if c.Reclaimable {
			freeable += c.Freeable
		}
	}
	if r.Totals.ReclaimableBytes != b.Freeable+freeable || r.Totals.ReclaimableWorktrees != 1 || r.Totals.ReclaimableCaches != 2 || r.Totals.UsedBytes != a.Bytes+b.Bytes+used || r.Totals.ReclaimableBytes > r.Totals.UsedBytes {
		t.Fatalf("totals %+v", r.Totals)
	}
	if !reflect.DeepEqual(before, gitSnapshot(t, f.repo)) {
		t.Fatal("the inventory wrote to the repository")
	}
	if _, err := os.Stat(filepath.Join(f.storage, "thr_lane_b", "gocache")); err != nil {
		t.Fatal("the inventory removed a cache")
	}
}

func TestLanesInventoryKeepsUntrackedWork(t *testing.T) {
	f := newLanesFixture(t) // lane b's worktree keeps its untracked file
	_, r, _ := f.run(t, f.runner(t, f.prs(), nil))
	for _, w := range r.Worktrees {
		if w.Reclaimable {
			t.Fatalf("a worktree with untracked work is reclaimable: %+v", w)
		}
		if w.Path == f.laneB && !strings.Contains(w.Reason, "1 uncommitted or untracked") {
			t.Fatalf("reason %+v", w)
		}
	}
	if r.Totals.ReclaimableBytes != 0 {
		t.Fatalf("totals %+v", r.Totals)
	}
}

func TestLanesInventoryWithoutPullRequestsReclaimsNothing(t *testing.T) {
	f := newLanesFixture(t)
	if err := os.Remove(filepath.Join(f.laneB, "untracked.txt")); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, out string
		err       error
	}{{"command failed", "", errors.New("example failure")}, {"not a listing", `{"message":"example"}`, nil}, {"unknown state", `[{"number":1,"state":"DRAFT","headRefName":"example-b","headRefOid":"` + f.headB + `"}]`, nil}} {
		code, r, out := f.run(t, f.runner(t, c.out, c.err))
		if code != exitFailed || r.Complete || r.Totals.ReclaimableBytes != 0 || !strings.Contains(out, "could not be read") {
			t.Fatalf("%s: %d %+v", c.name, code, r)
		}
	}
}
