package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/remote"
	"github.com/looptender/looptender/internal/remote/remotetest"
	"github.com/looptender/looptender/internal/workdiff"
)

func runDiffTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Example",
		"GIT_AUTHOR_EMAIL=example@example.com",
		"GIT_COMMITTER_NAME=Example",
		"GIT_COMMITTER_EMAIL=example@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func setupLaneGitWorktree(t *testing.T, stateDir, laneID string) (repoDir, wtDir string) {
	t.Helper()
	repoDir = filepath.Join(t.TempDir(), "example-repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runDiffTestGit(t, repoDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "app.go"), []byte("package app\n\nfunc Version() string { return \"v1\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runDiffTestGit(t, repoDir, "add", "app.go")
	runDiffTestGit(t, repoDir, "commit", "-m", "initial")

	laneDir := nativelane.LaneDir(stateDir, laneID)
	if err := os.MkdirAll(laneDir, 0o700); err != nil {
		t.Fatal(err)
	}
	wtDir = filepath.Join(laneDir, "worktree")
	runDiffTestGit(t, repoDir, "worktree", "add", "-b", "lt/"+laneID, "--", wtDir, "main")

	if err := os.WriteFile(filepath.Join(wtDir, "app.go"), []byte("package app\n\nfunc Version() string { return \"v2-lane-secret-diff-marker\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtDir, "notes.txt"), []byte("added in lane\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runDiffTestGit(t, wtDir, "add", "app.go", "notes.txt")
	runDiffTestGit(t, wtDir, "commit", "-m", "lane update")

	if err := os.WriteFile(filepath.Join(wtDir, "wip.txt"), []byte("untracked wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return repoDir, wtDir
}

func setupStudioWorkDiffFixture(t *testing.T, person bool) (*panelHandler, string, string, string, string, *config.Config, string) {
	t.Helper()
	isolateTestUserDir(t, t.TempDir())
	cfg := deliveryFixture(t)
	regDir := filepath.Join(t.TempDir(), "registry")
	stateDir, err := canonicalFuturePath(cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := registry.Add(regDir, cfg.Loop.Name, cfg.Path(), stateDir)
	if err != nil {
		t.Fatal(err)
	}
	key := dockKey(entry.ID)
	laneID := "diff-lane"
	repoDir, wtDir := setupLaneGitWorktree(t, stateDir, laneID)
	writeStudioLanes(t, stateDir, []nativelane.Lane{{
		ID:        laneID,
		Loop:      entry.Loop,
		Route:     "claude-main",
		Adapter:   "claude",
		Backend:   nativelane.BackendHeadless,
		Repo:      repoDir,
		Base:      "main",
		Branch:    "lt/" + laneID,
		Worktree:  wtDir,
		SpawnedAt: deliveryNow().Add(-20 * time.Minute),
		State:     nativelane.Running,
	}})

	acctRoot := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(acctRoot); err == nil {
		acctRoot = resolved
	}
	accountsDir := filepath.Join(acctRoot, "accounts")
	acctDataDir := filepath.Join(acctRoot, "claude-acct")
	if err := os.MkdirAll(acctDataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cliStub := filepath.Join(acctRoot, "claude-cli")
	if err := os.WriteFile(cliStub, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	var acctID string
	if err := accounts.Update(accountsDir, func(f *accounts.File) error {
		e := accounts.NewEntry(*f, accounts.Entry{
			Label:     "Claude Main",
			Provider:  "claude-code",
			Mode:      "explicit_directory",
			Directory: acctDataDir,
			CLI:       cliStub,
			Workdir:   acctRoot,
		}, "person", deliveryNow(), []string{"HOME=/example"})
		f.Entries = append(f.Entries, e)
		acctID = e.ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := accounts.SetReserve(accountsDir, acctID, 25, true, accounts.ReserveChanger{By: "person", Caller: "person", Via: "panel"}, deliveryNow()); err != nil {
		t.Fatal(err)
	}
	routesPath, err := config.StandardRoutesPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(routesPath), 0o700); err != nil {
		t.Fatal(err)
	}
	routesYAML := fmt.Sprintf("version: 1\nredundancy: {min_healthy: 1, span: provider}\nprobe: {every: 4h, ttl: 6h}\nroutes:\n  - id: claude-main\n    provider: claude-code\n    model: example-sonnet\n    effort: high\n    group: claude-main-limit\n    enter: headless\n    account_dir: %q\n    account: %q\n", acctDataDir, acctID)
	if err := os.WriteFile(routesPath, []byte(routesYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	st, err := newPanelState(47612, time.Minute, deliveryNow)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := st.newSessionFor(person)
	if err != nil {
		t.Fatal(err)
	}
	reader := &dockReader{
		ctx:         context.Background(),
		directory:   regDir,
		accountsDir: accountsDir,
		refresh:     dockDefaultRefresh,
		staleAfter:  defaultStaleAfter,
		now:         deliveryNow,
		query:       inspectDaemon,
	}
	api, err := newStudioAPI(reader, dockDefaultRefresh, "")
	if err != nil {
		t.Fatal(err)
	}
	changes, err := newPanelChanges(context.Background(), regDir, reader, deliveryNow(), deliveryNow)
	if err != nil {
		t.Fatal(err)
	}
	changes.caller = ""
	changes.supervised = false
	changes.personSession = st.personSession
	h := &panelHandler{state: st, guard: newDockGuard(47612), studio: api, changes: changes}
	api.mount(h)
	return h, sess, key, laneID, stateDir, cfg, wtDir
}

func TestStudioWorkDiffHappyPathPRHeaderAndSnapshotIsolation(t *testing.T) {
	h, sess, key, laneID, _, cfg, _ := setupStudioWorkDiffFixture(t, true)
	deliveryTrack(t, cfg)
	calls := 0
	if _, err := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, realDeliveryOps()); err != nil {
		t.Fatal(err)
	}
	callsBefore := calls

	snap := studioLocalRequest(h, sess, http.MethodGet, studioSnapshotPath, nil)
	if snap.Code != http.StatusOK {
		t.Fatalf("snapshot %d: %s", snap.Code, snap.Body.String())
	}
	if strings.Contains(snap.Body.String(), "v2-lane-secret-diff-marker") {
		t.Fatalf("snapshot leaked raw diff text: %s", snap.Body.String())
	}

	resp := studioLocalRequest(h, sess, http.MethodGet, "api/v2/work/"+key+"/lanes/"+laneID+"/diff", nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("diff %d: %s", resp.Code, resp.Body.String())
	}
	if calls != callsBefore {
		t.Fatalf("diff triggered unexpected PR network calls: before=%d after=%d", callsBefore, calls)
	}
	var doc studioLaneDiffDoc
	if err := json.Unmarshal(resp.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.SchemaVersion != studioSchemaVersion || doc.Loop != key || doc.Lane != laneID {
		t.Fatalf("unexpected metadata: %+v", doc)
	}
	if doc.Branch != "lt/"+laneID || doc.Base != "main" || !doc.BaseResolved || doc.Ahead != 1 || doc.Behind != 0 {
		t.Fatalf("unexpected branch/base: %+v", doc)
	}
	if !doc.Dirty || doc.UntrackedFiles != 1 {
		t.Fatalf("unexpected dirty state: dirty=%v untracked=%d", doc.Dirty, doc.UntrackedFiles)
	}
	if len(doc.Files) != 3 || doc.Truncated {
		t.Fatalf("unexpected files/truncated: len=%d trunc=%v files=%+v", len(doc.Files), doc.Truncated, doc.Files)
	}
	if !strings.Contains(doc.Diff, "v2-lane-secret-diff-marker") {
		t.Fatalf("diff missing expected change:\n%s", doc.Diff)
	}
	if doc.PR.Status != "cached" || doc.PR.Number == 0 || !strings.HasPrefix(doc.PR.URL, "https://github.com/") || doc.PR.Checks == nil || doc.PR.Checks.Failed != 1 {
		t.Fatalf("unexpected PR summary: %+v", doc.PR)
	}
	if doc.Header.Provider != "claude-code" || doc.Header.ProviderName != "Claude Code" || doc.Header.Model != "example-sonnet" || doc.Header.Effort != "high" || doc.Header.AccountLabel != "Claude Main" || doc.Header.ReservePercent != 25 || doc.Header.ReserveStatus != "unknown" {
		t.Fatalf("unexpected header: %+v", doc.Header)
	}
}

func TestStudioWorkDiffTruncationAndFileCap(t *testing.T) {
	h, sess, key, laneID, _, _, wtDir := setupStudioWorkDiffFixture(t, true)
	var big strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&big, "line-%03d-padding-to-exceed-cap\n", i)
	}
	for i := 0; i < 4; i++ {
		if err := os.WriteFile(filepath.Join(wtDir, fmt.Sprintf("f%d.txt", i)), []byte(big.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runDiffTestGit(t, wtDir, "add", ".")
	runDiffTestGit(t, wtDir, "commit", "-m", "bulk files")

	h.studio.work.diffOpts = workdiff.Options{
		MaxDiffBytes: 200,
		MaxDiffLines: 100,
		MaxFiles:     2,
	}
	resp := studioLocalRequest(h, sess, http.MethodGet, "api/v2/work/"+key+"/lanes/"+laneID+"/diff", nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("diff %d: %s", resp.Code, resp.Body.String())
	}
	var doc studioLaneDiffDoc
	if err := json.Unmarshal(resp.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if !doc.Truncated || doc.DiffBytes > 200 {
		t.Fatalf("expected byte truncation: truncated=%v bytes=%d", doc.Truncated, doc.DiffBytes)
	}
	if !doc.FilesTruncated || len(doc.Files) != 2 || doc.OmittedFiles < 1 {
		t.Fatalf("expected file cap: len=%d omitted=%d trunc=%v", len(doc.Files), doc.OmittedFiles, doc.FilesTruncated)
	}
}

func TestStudioWorkDiffNonPerson403AndMethodNotAllowed(t *testing.T) {
	t.Run("non_person_session_403", func(t *testing.T) {
		h, sess, key, laneID, _, _, _ := setupStudioWorkDiffFixture(t, false)
		resp := studioLocalRequest(h, sess, http.MethodGet, "api/v2/work/"+key+"/lanes/"+laneID+"/diff", nil)
		if resp.Code != http.StatusForbidden || strings.Contains(resp.Body.String(), "v2-lane-secret-diff-marker") {
			t.Fatalf("got %d: %s", resp.Code, resp.Body.String())
		}
	})

	t.Run("bb_caller_panel_403", func(t *testing.T) {
		h, sess, key, laneID, _, _, _ := setupStudioWorkDiffFixture(t, true)
		h.changes.caller = "thr_example"
		resp := studioLocalRequest(h, sess, http.MethodGet, "api/v2/work/"+key+"/lanes/"+laneID+"/diff", nil)
		if resp.Code != http.StatusForbidden || strings.Contains(resp.Body.String(), "v2-lane-secret-diff-marker") {
			t.Fatalf("got %d: %s", resp.Code, resp.Body.String())
		}
	})

	t.Run("supervised_panel_403", func(t *testing.T) {
		h, sess, key, laneID, _, _, _ := setupStudioWorkDiffFixture(t, true)
		h.changes.supervised = true
		resp := studioLocalRequest(h, sess, http.MethodGet, "api/v2/work/"+key+"/lanes/"+laneID+"/diff", nil)
		if resp.Code != http.StatusForbidden || strings.Contains(resp.Body.String(), "v2-lane-secret-diff-marker") {
			t.Fatalf("got %d: %s", resp.Code, resp.Body.String())
		}
	})

	t.Run("studio_dir_files_served_403", func(t *testing.T) {
		h, sess, key, laneID, _, _, _ := setupStudioWorkDiffFixture(t, true)
		h.state.filesServed = true
		resp := studioLocalRequest(h, sess, http.MethodGet, "api/v2/work/"+key+"/lanes/"+laneID+"/diff", nil)
		if resp.Code != http.StatusForbidden || strings.Contains(resp.Body.String(), "v2-lane-secret-diff-marker") {
			t.Fatalf("got %d: %s", resp.Code, resp.Body.String())
		}
	})

	t.Run("read_only_panel_403", func(t *testing.T) {
		h, sess, key, laneID, _, _, _ := setupStudioWorkDiffFixture(t, true)
		h.changes = nil
		resp := studioLocalRequest(h, sess, http.MethodGet, "api/v2/work/"+key+"/lanes/"+laneID+"/diff", nil)
		if resp.Code != http.StatusForbidden || strings.Contains(resp.Body.String(), "v2-lane-secret-diff-marker") {
			t.Fatalf("got %d: %s", resp.Code, resp.Body.String())
		}
	})

	t.Run("post_diff_405", func(t *testing.T) {
		h, sess, key, laneID, _, _, _ := setupStudioWorkDiffFixture(t, true)
		resp := studioLocalRequest(h, sess, http.MethodPost, "api/v2/work/"+key+"/lanes/"+laneID+"/diff", map[string]string{})
		if resp.Code != http.StatusMethodNotAllowed {
			t.Fatalf("POST diff got %d, want 405: %s", resp.Code, resp.Body.String())
		}
	})
}

func TestStudioWorkDiffContainment403AndZeroGitWrites(t *testing.T) {
	h, sess, key, laneID, stateDir, _, wtDir := setupStudioWorkDiffFixture(t, true)

	if runtime.GOOS != "windows" {
		logFile := filepath.Join(t.TempDir(), "git.log")
		wrapper := filepath.Join(t.TempDir(), "git-wrap.sh")
		realGit, err := exec.LookPath("git")
		if err != nil {
			t.Fatal(err)
		}
		script := fmt.Sprintf("#!/bin/sh\necho \"$*\" >> %q\nexec %q \"$@\"\n", logFile, realGit)
		if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		h.studio.work.diffOpts.GitBin = wrapper
		resp := studioLocalRequest(h, sess, http.MethodGet, "api/v2/work/"+key+"/lanes/"+laneID+"/diff", nil)
		if resp.Code != http.StatusOK {
			t.Fatalf("diff with wrapper %d: %s", resp.Code, resp.Body.String())
		}
		rawLog, err := os.ReadFile(logFile)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(rawLog)), "\n") {
			if !strings.Contains(line, "--no-optional-locks") {
				t.Errorf("missing --no-optional-locks: %s", line)
			}
			for _, bad := range []string{"fetch", "merge-tree", "add", "commit", "checkout", "reset", "gc"} {
				if strings.Contains(" "+line+" ", " "+bad+" ") {
					t.Errorf("forbidden git command %q: %s", bad, line)
				}
			}
		}
		h.studio.work.diffOpts.GitBin = ""
	}

	escapeDir := t.TempDir()
	writeStudioLanes(t, stateDir, []nativelane.Lane{{
		ID:        laneID,
		Loop:      "example-loop",
		Route:     "primary",
		Adapter:   "claude",
		Backend:   nativelane.BackendHeadless,
		Repo:      escapeDir,
		Base:      "main",
		Branch:    "lt/" + laneID,
		Worktree:  escapeDir,
		SpawnedAt: deliveryNow(),
		State:     nativelane.Running,
	}})
	respEscape := studioLocalRequest(h, sess, http.MethodGet, "api/v2/work/"+key+"/lanes/"+laneID+"/diff", nil)
	if respEscape.Code != http.StatusForbidden {
		t.Fatalf("escaped worktree got %d, want 403: %s", respEscape.Code, respEscape.Body.String())
	}
	if strings.Contains(respEscape.Body.String(), escapeDir) {
		t.Fatalf("403 leaked host path: %s", respEscape.Body.String())
	}

	symlinkWT := filepath.Join(nativelane.LaneDir(stateDir, laneID), "sym-wt")
	if err := os.Symlink(wtDir, symlinkWT); err != nil {
		t.Fatal(err)
	}
	writeStudioLanes(t, stateDir, []nativelane.Lane{{
		ID:        laneID,
		Loop:      "example-loop",
		Route:     "primary",
		Adapter:   "claude",
		Backend:   nativelane.BackendHeadless,
		Repo:      escapeDir,
		Base:      "main",
		Branch:    "lt/" + laneID,
		Worktree:  symlinkWT,
		SpawnedAt: deliveryNow(),
		State:     nativelane.Running,
	}})
	respSym := studioLocalRequest(h, sess, http.MethodGet, "api/v2/work/"+key+"/lanes/"+laneID+"/diff", nil)
	if respSym.Code != http.StatusForbidden {
		t.Fatalf("symlink worktree got %d, want 403: %s", respSym.Code, respSym.Body.String())
	}
}

func TestRemoteWorkDiffAuthenticatedAndUnauthenticated(t *testing.T) {
	isolateTestUserDir(t, t.TempDir())
	cfg := deliveryFixture(t)
	regDir := filepath.Join(t.TempDir(), "registry")
	stateDir, err := canonicalFuturePath(cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	entry, err := registry.Add(regDir, cfg.Loop.Name, cfg.Path(), stateDir)
	if err != nil {
		t.Fatal(err)
	}
	key := dockKey(entry.ID)
	laneID := "remote-diff"
	repoDir, wtDir := setupLaneGitWorktree(t, stateDir, laneID)
	writeStudioLanes(t, stateDir, []nativelane.Lane{{
		ID:        laneID,
		Loop:      entry.Loop,
		Route:     "primary",
		Adapter:   "claude",
		Backend:   nativelane.BackendHeadless,
		Repo:      repoDir,
		Base:      "main",
		Branch:    "lt/" + laneID,
		Worktree:  wtDir,
		SpawnedAt: deliveryNow(),
		State:     nativelane.Running,
	}})

	remoteDir := t.TempDir()
	svc, err := remote.New(remote.Options{Dir: remoteDir, Settings: remote.Settings{Version: 1, Enabled: true, Transport: remote.TransportNode, Host: remoteTestHost, AllowedLogins: []string{"person@example.com"}}, CanPair: true})
	if err != nil {
		t.Fatal(err)
	}
	tr := &fakeRemoteTransport{login: "person@example.com"}
	reader := &dockReader{ctx: context.Background(), directory: regDir, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, now: deliveryNow, query: inspectDaemon}
	rs, err := newRemoteServer(context.Background(), svc, tr, regDir, reader, dockDefaultRefresh, deliveryNow)
	if err != nil {
		t.Fatal(err)
	}
	h := &remoteHarness{t: t, svc: svc, rs: rs, tr: tr, key: remotetest.New(t, remoteTestHost)}

	diffPath := "/api/v2/work/" + key + "/lanes/" + laneID + "/diff"
	wUnauth := h.do(http.MethodGet, diffPath, nil, nil)
	if wUnauth.Code == http.StatusOK || strings.Contains(wUnauth.Body.String(), "v2-lane-secret-diff-marker") {
		t.Fatalf("unauthenticated remote diff should be rejected, got %d: %s", wUnauth.Code, wUnauth.Body.String())
	}

	h.pairAndSignIn()
	wAuthed := h.do(http.MethodGet, diffPath, nil, nil)
	if wAuthed.Code != http.StatusOK {
		t.Fatalf("authenticated remote diff got %d: %s", wAuthed.Code, wAuthed.Body.String())
	}
	var doc studioLaneDiffDoc
	if err := json.Unmarshal(wAuthed.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Header.Route != "primary" || doc.Branch != "lt/"+laneID || !strings.Contains(doc.Diff, "v2-lane-secret-diff-marker") {
		t.Fatal("expected the lane route, branch and change in the authenticated diff")
	}
	detail := h.do(http.MethodGet, "/api/v2/work/"+key+"/lanes/"+laneID+"?identifiers=1", nil, nil)
	var lane studioLaneDoc
	if detail.Code != http.StatusOK || json.Unmarshal(detail.Body.Bytes(), &lane) != nil || lane.Lane.ID != laneID || lane.Lane.Route != "" {
		t.Fatal("remote lane detail must withhold the route even though the diff includes it")
	}
}

func TestStudioWorkDiffConcurrentReadsRace(t *testing.T) {
	h, sess, key, laneID, _, _, _ := setupStudioWorkDiffFixture(t, true)
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp := studioLocalRequest(h, sess, http.MethodGet, "api/v2/work/"+key+"/lanes/"+laneID+"/diff", nil)
			if resp.Code != http.StatusOK {
				t.Errorf("concurrent diff got %d: %s", resp.Code, resp.Body.String())
			}
		}()
	}
	wg.Wait()
}

func TestStudioReserveStatusTable(t *testing.T) {
	rem := func(v float64) *float64 { return &v }
	cases := []struct {
		name    string
		reserve int
		state   string
		windows []studioWindow
		want    string
	}{
		{"not_set", 0, "reported", []studioWindow{{RemainingPercent: rem(50)}}, "not_set"},
		{"unknown_unreported", 20, "not_reported", []studioWindow{{RemainingPercent: rem(50)}}, "unknown"},
		{"unknown_empty_windows", 20, "reported", nil, "unknown"},
		{"at_reserve", 25, "reported", []studioWindow{{RemainingPercent: rem(25)}}, "at_reserve"},
		{"below_reserve", 25, "reported", []studioWindow{{RemainingPercent: rem(10)}}, "at_reserve"},
		{"near_reserve", 25, "reported", []studioWindow{{RemainingPercent: rem(32)}}, "near_reserve"},
		{"ok", 25, "reported", []studioWindow{{RemainingPercent: rem(60)}}, "ok"},
		{"prefers_non_ended", 25, "reported", []studioWindow{
			{RemainingPercent: rem(0), Ended: true},
			{RemainingPercent: rem(60), Ended: false},
		}, "ok"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := studioReserveStatus(tc.reserve, tc.state, tc.windows); got != tc.want {
				t.Fatalf("studioReserveStatus = %q, want %q", got, tc.want)
			}
		})
	}
}
