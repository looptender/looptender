package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/testpath"
)

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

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
	t.Setenv("BB_THREAD_ID", "thr_target")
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
	t.Helper()
	regDir := filepath.Join(filepath.Dir(panelDir), "registry")
	if _, err := os.Stat(regDir); err != nil {
		cfg, err := config.Load(f.config)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := registry.Add(regDir, "example-loop", f.config, cfg.Loop.StateDir); err != nil {
			t.Fatal(err)
		}
	}
	return &panelChanges{ctx: context.Background(), registry: regDir, reader: &dockReader{panelDir: panelDir}, now: time.Now, forms: map[string]panelForm{}, laneRun: f.runner(t, f.prs(), nil)}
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
	agent.caller = "thr_target"
	if got := approve(t, agent, id); got.Result == nil || got.Result.Outcome != "refused" {
		t.Fatalf("%+v", got)
	}
	supervised := cleanupPanel(f, t, panelDir)
	supervised.supervised = true
	if got := approve(t, supervised, id); got.Result == nil || got.Result.Outcome != "refused" {
		t.Fatalf("%+v", got)
	}
	person := cleanupPanel(f, t, panelDir)
	t.Setenv("BB_THREAD_ID", "thr_example_agent")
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
		{Repository: "/example/forged", Path: "/example/moved", Branch: "b1", Head: head},
		{Repository: "/example/forged", Path: "/example/refused", Branch: "b2", Head: head},
		{Repository: "/example/forged", Path: "/example/gone", Branch: "b3", Head: head},
	}, Caches: []laneCleanupCache{{Thread: "thr_lane", Path: cache, Bytes: 7}}}
	fresh := laneDiskInventory{Complete: true, StorageRoot: root, Worktrees: []laneDiskWorktree{
		{Repository: 1, Path: "/example/moved", Branch: "b1", Head: strings.Repeat("b", 40), Reclaimable: true},
		{Repository: 1, Path: "/example/refused", Branch: "b2", Head: head, Reclaimable: true},
	}, Caches: []laneDiskCache{{Thread: "thr_lane", Path: cache, Reclaimable: true}}}
	var removed []string
	o := runLaneCleanup(context.Background(), spec, fresh, map[int]string{1: "/example/repo"}, func(_ context.Context, repo, p string) error {
		if repo != "/example/repo" {
			t.Fatalf("removed through %s", repo)
		}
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

func TestRunLaneCleanupKeepsAWorktreeWhoseLanesChanged(t *testing.T) {
	head := strings.Repeat("a", 40)
	for _, tc := range []struct {
		name            string
		requested, read []string
		removed         bool
	}{
		{"the same lane", []string{"thr_a"}, []string{"thr_a"}, true},
		{"the same lanes in another order", []string{"thr_a", "thr_b"}, []string{"thr_b", "thr_a"}, true},
		{"a lane joined", []string{"thr_a"}, []string{"thr_a", "thr_b"}, false},
		{"a lane left", []string{"thr_a", "thr_b"}, []string{"thr_a"}, false},
		{"another lane", []string{"thr_a"}, []string{"thr_b"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := laneCleanupSpec{Worktrees: []laneCleanupWorktree{{Repository: "/example/repo", Path: "/example/tree", Branch: "b", Head: head, Threads: tc.requested}}}
			fresh := laneDiskInventory{Complete: true, Worktrees: []laneDiskWorktree{{Repository: 1, Path: "/example/tree", Branch: "b", Head: head, Threads: tc.read, Reclaimable: true}}}
			calls := 0
			o := runLaneCleanup(context.Background(), spec, fresh, map[int]string{1: "/example/repo"}, func(context.Context, string, string) error {
				calls++
				return nil
			})
			if (calls == 1) != tc.removed || (o.Worktrees == 1) != tc.removed || !tc.removed && (len(o.Kept) != 1 || !strings.Contains(o.Kept[0], "the lanes working in it changed")) {
				t.Fatalf("%d calls, %+v", calls, o)
			}
		})
	}
}

func TestLaneCleanupSpecRefusesPathsOutsideItsBounds(t *testing.T) {
	head := strings.Repeat("a", 40)
	good := laneCleanupSpec{ReadAt: time.Now(), ThreadStorage: testpath.Abs("/example/storage"), UsedBytes: 100, ReclaimableBytes: 30, Worktrees: []laneCleanupWorktree{{Repository: testpath.Abs("/example/repo"), Path: testpath.Abs("/example/tree"), Branch: "b", Head: head, Bytes: 20}}, Caches: []laneCleanupCache{{Thread: "thr_lane", Path: testpath.Abs("/example/storage/thr_lane/gocache"), Bytes: 10}}}
	if !good.valid() {
		t.Fatal("a valid spec is refused")
	}
	for name, mutate := range map[string]func(s *laneCleanupSpec){
		"notes as a cache":       func(s *laneCleanupSpec) { s.Caches[0].Path = testpath.Abs("/example/storage/thr_lane/notes") },
		"another lane's cache":   func(s *laneCleanupSpec) { s.Caches[0].Thread = "thr_other" },
		"cache outside storage":  func(s *laneCleanupSpec) { s.Caches[0].Path = testpath.Abs("/example/elsewhere/thr_lane/gocache") },
		"the repository itself":  func(s *laneCleanupSpec) { s.Worktrees[0].Path = testpath.Abs("/example/repo") },
		"relative worktree path": func(s *laneCleanupSpec) { s.Worktrees[0].Path = "tree" },
		"empty":                  func(s *laneCleanupSpec) { s.Worktrees, s.Caches = nil, nil },
		"inflated total":         func(s *laneCleanupSpec) { s.ReclaimableBytes, s.UsedBytes = 900<<30, 1000<<30 },
		"negative item":          func(s *laneCleanupSpec) { s.Caches[0].Bytes, s.Worktrees[0].Bytes = -10, 40 },
		"negative total":         func(s *laneCleanupSpec) { s.UsedBytes = -1 },
		"frees more than used":   func(s *laneCleanupSpec) { s.UsedBytes = 29 },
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

func TestProjectDockLaneDiskCountsEachListedPathOnce(t *testing.T) {
	at := time.Date(2030, 3, 4, 11, 0, 0, 0, time.UTC)
	req := func(loop string, readAt time.Time, used int64, trees map[string]int64, caches map[string]int64) handoffRequest {
		s := &laneCleanupSpec{ReadAt: readAt, UsedBytes: used}
		for p, n := range trees {
			s.Worktrees = append(s.Worktrees, laneCleanupWorktree{Path: p, Bytes: n})
			s.ReclaimableBytes += n
		}
		for p, n := range caches {
			s.Caches = append(s.Caches, laneCleanupCache{Path: p, Bytes: n})
			s.ReclaimableBytes += n
		}
		return handoffRequest{Kind: handoffKindLaneCleanup, Predecessor: handoffPredecessor{Loop: loop, ConfigPath: "/example/" + loop + ".yaml"}, LaneCleanup: s}
	}
	if projectDockLaneDisk(nil) != nil || projectDockLaneDisk([]handoffRequest{{Kind: handoffKindArchive}}) != nil {
		t.Fatal("numbers without a cleanup request")
	}
	d := projectDockLaneDisk([]handoffRequest{
		req("example-a", at, 10<<30, map[string]int64{"/example/tree-1": 4 << 30}, map[string]int64{"/example/storage/thr_a/gocache": 1 << 30}),
		req("example-a", at.Add(time.Hour), 12<<30, map[string]int64{"/example/tree-1": 5 << 30, "/example/tree-2": 3 << 30}, nil),
		req("example-b", at.Add(-time.Hour), 3<<30, nil, map[string]int64{"/example/storage/thr_a/gocache": 1 << 30}),
	})
	if d == nil || d.ReclaimableBytes != 9<<30 || d.Reclaimable != "9.0 GiB" || d.UsedBytes != 15<<30 || d.Loops != 2 || !d.MeasuredAt.Equal(at.Add(-time.Hour)) {
		t.Fatalf("%+v", d)
	}
	forged := req("example-c", at, 1<<40, map[string]int64{"/example/tree-9": 1 << 20}, nil)
	forged.LaneCleanup.ReclaimableBytes = 900 << 30
	if d := projectDockLaneDisk([]handoffRequest{forged}); d.ReclaimableBytes != 1<<20 {
		t.Fatalf("%+v", d)
	}
}

func TestLaneCleanupRefusesAnUnregisteredLoop(t *testing.T) {
	f, panelDir := newCleanupFixture(t)
	id := fileCleanup(t, f, panelDir)
	c := cleanupPanel(f, t, panelDir)
	c.registry = filepath.Join(t.TempDir(), "other-registry")
	if got := approve(t, c, id); got.Result == nil || got.Result.Outcome != "refused" || !strings.Contains(got.Result.Text, "not registered") {
		t.Fatalf("%+v", got)
	}
	if !exists(f.laneB) || !exists(filepath.Join(f.storage, "thr_lane_b", "gocache")) {
		t.Fatal("removed for an unregistered loop")
	}
}

func TestLaneCleanupEditedAfterReviewIsRefused(t *testing.T) {
	f, panelDir := newCleanupFixture(t)
	id := fileCleanup(t, f, panelDir)
	c := cleanupPanel(f, t, panelDir)
	prep := c.prepareHandoffRequest("example-session", id, panelHandoffApprove)
	if prep.Preview == nil {
		t.Fatalf("%+v", prep.Result)
	}
	if err := mutateHandoffRequests(panelDir, time.Now(), func(reqs []handoffRequest) ([]handoffRequest, error) {
		for i := range reqs {
			if reqs[i].ID == id {
				reqs[i].LaneCleanup.Caches = reqs[i].LaneCleanup.Caches[:1]
				reqs[i].LaneCleanup.ReclaimableBytes = reqs[i].LaneCleanup.Worktrees[0].Bytes + reqs[i].LaneCleanup.Caches[0].Bytes
				reqs[i].Digest = reqs[i].ComputeDigest()
			}
		}
		return reqs, nil
	}); err != nil {
		t.Fatal(err)
	}
	got := c.confirmHandoffRequest("example-session", id, panelHandoffApprove, prep.Preview.Form)
	if got.Result == nil || got.Result.Outcome != "review_again" {
		t.Fatalf("%+v", got.Result)
	}
	if !exists(f.laneB) || !exists(filepath.Join(f.storage, "thr_lane_b", "gocache")) || !exists(filepath.Join(f.storage, "thr_lane_b", "npm-cache")) {
		t.Fatal("removed after the request changed")
	}
}

func TestLaneCleanupApprovalFromAWindowNotOpenedByAPersonIsForbidden(t *testing.T) {
	f, panelDir := newCleanupFixture(t)
	id := fileCleanup(t, f, panelDir)
	c := cleanupPanel(f, t, panelDir)
	c.personSession = func(string) bool { return false }
	for _, step := range []string{"prepare", "confirm"} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"kind":"handoff","id":"`+id+`","action":"approve"}`))
		req.Header.Set(panelFormHeader, c.prepareValue("example-session"))
		w := httptest.NewRecorder()
		c.serve(w, req, studioApprovalsPrefix+step, "example-session")
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s: %d %s", step, w.Code, w.Body.String())
		}
	}
	if !exists(f.laneB) || !exists(filepath.Join(f.storage, "thr_lane_b", "gocache")) {
		t.Fatal("removed without a person")
	}
	withoutAgentMarkers(t)
	c.personSession = func(string) bool { return true }
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"kind":"handoff","id":"`+id+`","action":"reject"}`))
	req.Header.Set(panelFormHeader, c.prepareValue("example-session"))
	w := httptest.NewRecorder()
	c.serve(w, req, studioApprovalsPrefix+"prepare", "example-session")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Reject lane cleanup") {
		t.Fatalf("reject: %d %s", w.Code, w.Body.String())
	}
}

func TestRealDirectoryUnderRefusesALinkAbove(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links")
	}
	root := t.TempDir()
	elsewhere := filepath.Join(root, "elsewhere", "gocache")
	if err := os.MkdirAll(elsewhere, 0o700); err != nil {
		t.Fatal(err)
	}
	storage := filepath.Join(root, "storage")
	if err := os.MkdirAll(storage, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "elsewhere"), filepath.Join(storage, "thr_lane")); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(storage, "thr_lane", "gocache")
	if realDirectoryUnder(storage, cache) {
		t.Fatal("a cache reached through a link counts as real")
	}
	spec := laneCleanupSpec{ThreadStorage: storage, Caches: []laneCleanupCache{{Thread: "thr_lane", Path: cache}}}
	fresh := laneDiskInventory{StorageRoot: storage, Caches: []laneDiskCache{{Thread: "thr_lane", Path: cache, Reclaimable: true}}}
	o := runLaneCleanup(context.Background(), spec, fresh, nil, nil)
	if o.Caches != 0 || !exists(elsewhere) {
		t.Fatalf("removed through a link: %+v", o)
	}
	if !realDirectoryUnder(filepath.Join(root, "elsewhere"), elsewhere) {
		t.Fatal("a real directory refused")
	}
}
