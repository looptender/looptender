package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
)

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

// cleanupFixture is a lanes fixture whose lane b worktree is reclaimable,
// with a panel directory for requests.
func newCleanupFixture(t *testing.T) (*lanesFixture, string) {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	f := newLanesFixture(t)
	if err := os.Remove(filepath.Join(f.laneB, "untracked.txt")); err != nil {
		t.Fatal(err)
	}
	panelDir := filepath.Join(t.TempDir(), "panel")
	if err := os.MkdirAll(panelDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return f, panelDir
}

func (f *lanesFixture) cleanup(t *testing.T, runner doctorRun, extra ...string) (int, string) {
	t.Helper()
	var out, errs bytes.Buffer
	code := lanesCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, append([]string{"cleanup", "-c", f.config, "--thread-storage", f.storage}, extra...), runner, runner)
	return code, out.String() + errs.String()
}

func TestLaneCleanupDryRunRemovesNothing(t *testing.T) {
	f, panelDir := newCleanupFixture(t)
	code, out := f.cleanup(t, f.runner(t, f.prs(), nil), "--panel-dir", panelDir)
	if code != exitOK || !strings.Contains(out, "Dry run: nothing was removed") || !strings.Contains(out, "1 worktrees and 2 caches") {
		t.Fatalf("%d %s", code, out)
	}
	if !exists(f.laneB) || !exists(filepath.Join(f.storage, "thr_lane_b", "gocache")) || exists(filepath.Join(panelDir, handoffRequestFile)) {
		t.Fatal("a dry run changed something")
	}
}

func fileCleanup(t *testing.T, f *lanesFixture, panelDir string) string {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "thr_target") // an agent may file a request
	code, out := f.cleanup(t, f.runner(t, f.prs(), nil), "--request", "--json", "--panel-dir", panelDir)
	t.Setenv("BB_THREAD_ID", "")
	var r struct {
		Outcome, Request string
	}
	if code != exitOK || json.Unmarshal([]byte(out), &r) != nil || r.Outcome != "requested" || !handoffRequestIDPattern.MatchString(r.Request) {
		t.Fatalf("%d %s", code, out)
	}
	if !exists(f.laneB) || !exists(filepath.Join(f.storage, "thr_lane_b", "gocache")) {
		t.Fatal("filing a request removed something")
	}
	return r.Request
}

func cleanupPanel(f *lanesFixture, t *testing.T, panelDir string) *panelChanges {
	return &panelChanges{ctx: context.Background(), reader: &dockReader{panelDir: panelDir}, now: time.Now, forms: map[string]panelForm{}, laneRun: f.runner(t, f.prs(), nil)}
}

func approve(t *testing.T, c *panelChanges, id string) panelChangeReply {
	t.Helper()
	prep := c.prepareHandoffRequest("example-session", id, panelHandoffApprove)
	if prep.Preview == nil {
		return prep
	}
	return c.confirmHandoffRequest("example-session", id, panelHandoffApprove, prep.Preview.Form)
}

func TestLaneCleanupApprovedByAPersonFreesOnlyListedItems(t *testing.T) {
	f, panelDir := newCleanupFixture(t)
	id := fileCleanup(t, f, panelDir)
	reqs := loadPendingHandoffRequests(panelDir, time.Now())
	if len(reqs) != 1 || reqs[0].Kind != handoffKindLaneCleanup || reqs[0].RequestedBy != "thr_target" || len(reqs[0].LaneCleanup.Worktrees) != 1 || len(reqs[0].LaneCleanup.Caches) != 2 {
		t.Fatalf("%+v", reqs)
	}
	got := approve(t, cleanupPanel(f, t, panelDir), id)
	if got.Result == nil || got.Result.Outcome != "done" || !strings.Contains(got.Result.Text, "1 worktrees and 2 caches") {
		t.Fatalf("%+v", got.Result)
	}
	if exists(f.laneB) || exists(filepath.Join(f.storage, "thr_lane_b", "gocache")) || exists(filepath.Join(f.storage, "thr_lane_b", "npm-cache")) {
		t.Fatal("an approved item was not freed")
	}
	for _, kept := range []string{f.laneA, f.repo, filepath.Join(f.storage, "thr_lane_b", "notes", "report.md"), filepath.Join(f.storage, "thr_lane_a", "gocache"), filepath.Join(f.storage, "thr_lane_c", "gocache")} {
		if !exists(kept) {
			t.Fatalf("%s was removed", kept)
		}
	}
	if _, st, _ := findHandoffRequest(panelDir, id, time.Now()); st != handoffStatusApproved {
		t.Fatalf("request %s", st)
	}
	// The branch is kept: git worktree remove deletes the checkout only.
	if out, err := execGit(f.repo, "branch", "--list", "example-b"); err != nil || !strings.Contains(out, "example-b") {
		t.Fatalf("branch gone: %v %s", err, out)
	}
}

func TestLaneCleanupKeepsWhatChangedSinceTheRequest(t *testing.T) {
	f, panelDir := newCleanupFixture(t)
	id := fileCleanup(t, f, panelDir)
	if err := os.WriteFile(filepath.Join(f.laneB, "new-work.txt"), []byte("example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := approve(t, cleanupPanel(f, t, panelDir), id)
	if got.Result == nil || got.Result.Outcome != "refused" || !strings.Contains(got.Result.Text, "1 uncommitted or untracked") {
		t.Fatalf("%+v", got.Result)
	}
	if !exists(filepath.Join(f.laneB, "new-work.txt")) || !exists(filepath.Join(f.storage, "thr_lane_b", "gocache")) {
		t.Fatal("a changed item was removed")
	}
}

func TestLaneCleanupIsNeverApprovedByAnAgent(t *testing.T) {
	f, panelDir := newCleanupFixture(t)
	id := fileCleanup(t, f, panelDir)
	agent := cleanupPanel(f, t, panelDir)
	agent.caller = "thr_target" // a panel the loop's own thread started
	if got := approve(t, agent, id); got.Result == nil || got.Result.Outcome != "refused" {
		t.Fatalf("%+v", got)
	}
	supervised := cleanupPanel(f, t, panelDir)
	supervised.supervised = true
	if got := approve(t, supervised, id); got.Result == nil || got.Result.Outcome != "refused" {
		t.Fatalf("%+v", got)
	}
	person := cleanupPanel(f, t, panelDir)
	t.Setenv("BB_THREAD_ID", "thr_example_agent") // the panel process carries a thread
	if got := approve(t, person, id); got.Result == nil || got.Result.Outcome != "refused" {
		t.Fatalf("%+v", got)
	}
	if !exists(f.laneB) || !exists(filepath.Join(f.storage, "thr_lane_b", "gocache")) {
		t.Fatal("removed without a person")
	}
	if _, st, _ := findHandoffRequest(panelDir, id, time.Now()); st != handoffStatusPending {
		t.Fatalf("request %s", st)
	}
}

func TestRunLaneCleanupChecksEachItemAgain(t *testing.T) {
	head := strings.Repeat("a", 40)
	root := t.TempDir()
	cache := filepath.Join(root, "thr_lane", "gocache")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	spec := laneCleanupSpec{ThreadStorage: root, Worktrees: []laneCleanupWorktree{
		{Repository: "/example/repo", Path: "/example/moved", Branch: "b1", Head: head},
		{Repository: "/example/repo", Path: "/example/refused", Branch: "b2", Head: head},
		{Repository: "/example/repo", Path: "/example/gone", Branch: "b3", Head: head},
	}, Caches: []laneCleanupCache{{Thread: "thr_lane", Path: cache, Bytes: 7}}}
	fresh := laneDiskInventory{Complete: true, StorageRoot: root, Worktrees: []laneDiskWorktree{
		{Path: "/example/moved", Branch: "b1", Head: strings.Repeat("b", 40), Reclaimable: true},
		{Path: "/example/refused", Branch: "b2", Head: head, Reclaimable: true},
	}, Caches: []laneDiskCache{{Thread: "thr_lane", Path: cache, Reclaimable: true}}}
	var removed []string
	o := runLaneCleanup(context.Background(), spec, fresh, func(_ context.Context, _, p string) error {
		removed = append(removed, p)
		return errors.New("example refusal")
	})
	if len(removed) != 1 || removed[0] != "/example/refused" || o.Worktrees != 0 || o.Caches != 1 || o.Freed != 7 || len(o.Kept) != 3 || exists(cache) {
		t.Fatalf("%v %+v", removed, o)
	}
	for i, want := range []string{"commit or branch changed", "refused it", "no longer listed"} {
		if !strings.Contains(o.Kept[i], want) {
			t.Fatalf("%d: %s", i, o.Kept[i])
		}
	}
}

func TestLaneCleanupSpecRefusesPathsOutsideItsBounds(t *testing.T) {
	head := strings.Repeat("a", 40)
	good := laneCleanupSpec{ReadAt: time.Now(), ThreadStorage: "/example/storage", Worktrees: []laneCleanupWorktree{{Repository: "/example/repo", Path: "/example/tree", Branch: "b", Head: head}}, Caches: []laneCleanupCache{{Thread: "thr_lane", Path: "/example/storage/thr_lane/gocache"}}}
	if !good.valid() {
		t.Fatal("a valid spec is refused")
	}
	for name, mutate := range map[string]func(s *laneCleanupSpec){
		"notes as a cache":       func(s *laneCleanupSpec) { s.Caches[0].Path = "/example/storage/thr_lane/notes" },
		"another lane's cache":   func(s *laneCleanupSpec) { s.Caches[0].Thread = "thr_other" },
		"cache outside storage":  func(s *laneCleanupSpec) { s.Caches[0].Path = "/example/elsewhere/thr_lane/gocache" },
		"the repository itself":  func(s *laneCleanupSpec) { s.Worktrees[0].Path = "/example/repo" },
		"relative worktree path": func(s *laneCleanupSpec) { s.Worktrees[0].Path = "tree" },
		"empty":                  func(s *laneCleanupSpec) { s.Worktrees, s.Caches = nil, nil },
	} {
		s := good
		s.Worktrees = append([]laneCleanupWorktree(nil), good.Worktrees...)
		s.Caches = append([]laneCleanupCache(nil), good.Caches...)
		mutate(&s)
		if s.valid() {
			t.Errorf("%s: accepted", name)
		}
	}
}

func execGit(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	return string(out), err
}

func TestProjectDockLaneDiskSumsTheLatestPendingRequestPerLoop(t *testing.T) {
	at := time.Date(2030, 3, 4, 11, 0, 0, 0, time.UTC)
	req := func(loop string, readAt time.Time, used, free int64) handoffRequest {
		return handoffRequest{Kind: handoffKindLaneCleanup, Predecessor: handoffPredecessor{Loop: loop, ConfigPath: "/example/" + loop + ".yaml"}, LaneCleanup: &laneCleanupSpec{ReadAt: readAt, UsedBytes: used, ReclaimableBytes: free}}
	}
	if projectDockLaneDisk(nil) != nil || projectDockLaneDisk([]handoffRequest{{Kind: handoffKindArchive}}) != nil {
		t.Fatal("numbers without a cleanup request")
	}
	d := projectDockLaneDisk([]handoffRequest{
		req("example-a", at, 10<<30, 8<<30),
		req("example-a", at.Add(time.Hour), 12<<30, 9<<30), // newer: replaces the first
		req("example-b", at.Add(-time.Hour), 3<<30, 1<<30),
	})
	if d == nil || d.UsedBytes != 15<<30 || d.ReclaimableBytes != 10<<30 || d.Used != "15 GiB" || d.Reclaimable != "10 GiB" || d.Loops != 2 || !d.MeasuredAt.Equal(at.Add(-time.Hour)) {
		t.Fatalf("%+v", d)
	}
}
