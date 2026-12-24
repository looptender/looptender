package nativelane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/testpath"
)

func codexRequest(t *testing.T, dir, id string) Request {
	r := spawnRequest(t, dir, id)
	r.Agent = codexRoute("workspace-write")
	r.AllowedRepos = []string{exampleRepo}
	return r
}

func startDeps(f *fakeSpawn, now time.Time, admitted bool) StartDeps {
	return StartDeps{Deps: f.deps(now), Admitted: func() bool { return admitted }, SpentUntil: func(string) (time.Time, error) { return time.Time{}, nil }, AllowedRepos: []string{exampleRepo}}
}

func enableCodex(t *testing.T, dir string, maxActive, maxPerDay int) {
	t.Helper()
	if err := Enable(dir, maxActive, maxPerDay, "codex"); err != nil {
		t.Fatal(err)
	}
	if err := EnsureRequestsDir(dir); err != nil {
		t.Fatal(err)
	}
}

func codexResolver(route string) (config.Agent, bool) {
	if route != "primary" {
		return config.Agent{}, false
	}
	return codexRoute("workspace-write"), true
}

func TestRequestSpawnChecksBeforeWriting(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	dir := t.TempDir()
	if _, err := RequestSpawn(codexRequest(t, dir, "docs"), now); !errors.Is(err, ErrDisabled) {
		t.Fatalf("disabled: %v", err)
	}
	Enable(dir, 2, 3, "claude-code")
	if _, err := RequestSpawn(codexRequest(t, dir, "docs"), now); err == nil || !strings.Contains(err.Error(), "lane provider") {
		t.Fatalf("provider: %v", err)
	}
	enableCodex(t, dir, 2, 3)
	bad := codexRequest(t, dir, "docs")
	bad.Agent = codexRoute("danger-full-access")
	if _, err := RequestSpawn(bad, now); err == nil {
		t.Fatal("a refused profile was requested")
	}
	spent := codexRequest(t, dir, "docs")
	spent.SpentUntil = now.Add(time.Hour)
	if _, err := RequestSpawn(spent, now); !errors.Is(err, ErrWindowSpent) {
		t.Fatalf("spent: %v", err)
	}
	if n := checkedPendingCount(t, dir); n != 0 {
		t.Fatalf("%d requests written by refused calls", n)
	}
	if _, err := RequestSpawn(codexRequest(t, dir, "docs"), now); err != nil {
		t.Fatal(err)
	}
	if _, err := RequestSpawn(codexRequest(t, dir, "docs"), now); err == nil {
		t.Fatal("a duplicate request was written")
	}
	if _, err := RequestSpawn(codexRequest(t, dir, "tests"), now); err != nil {
		t.Fatal(err)
	}
	if _, err := RequestSpawn(codexRequest(t, dir, "third"), now); !errors.Is(err, ErrCap) {
		t.Fatalf("pending requests did not count toward max-active: %v", err)
	}
	if _, err := os.Stat(LaneDir(dir, "docs")); !os.IsNotExist(err) {
		t.Fatal("a request created a lane directory")
	}
	if rec, _, _ := Load(dir); len(rec.Lanes) != 0 {
		t.Fatal("a request wrote the lanes record")
	}
}

func TestStartRequestedStartsEachRequestAtMostOnce(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	dir := t.TempDir()
	enableCodex(t, dir, 3, 10)
	want := []string{"docs", "tests"}
	briefs := map[string]string{"docs": "Update the example guide.", "tests": "Check the example output."}
	for _, id := range want {
		req := codexRequest(t, dir, id)
		if err := os.WriteFile(req.PromptFile, []byte(briefs[id]), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := RequestSpawn(req, now); err != nil {
			t.Fatal(err)
		}
	}
	f := &fakeSpawn{}
	if res, err := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, false)); err != nil || len(res) != 0 || len(f.started) != 0 || checkedPendingCount(t, dir) != len(want) {
		t.Fatalf("started under load: %+v %v", res, err)
	}
	res, err := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, true))
	if err != nil || len(res) != len(want) || len(f.started) != len(want) || checkedPendingCount(t, dir) != 0 {
		t.Fatalf("start: %+v %v started %d", res, err, len(f.started))
	}
	for i, agent := range f.started {
		c := agent.Codex
		if agent.Adapter != "codex" || c == nil {
			t.Fatalf("start %d did not use Codex", i)
		}
		id := c.Env[EnvLaneID]
		if id != want[i] {
			t.Fatalf("start %d used lane %q, want %q", i, id, want[i])
		}
		if f.prompts[i] != briefs[id]+HandoffInstructions(id) {
			t.Fatalf("incorrect brief or handoff instructions for %q", id)
		}
		if f.startedDir[i] != TurnDir(dir, id) || c.Workdir != filepath.Join(LaneDir(dir, id), worktreeName) ||
			c.Env[EnvHandoff] != HandoffPath(dir, id) || len(c.AddDirs) != 1 || c.AddDirs[0] != OutDir(dir, id) {
			t.Fatalf("incorrect turn, worktree or handoff paths for %q", id)
		}
	}
	res, err = StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, true))
	if err != nil || len(res) != 0 || len(f.started) != len(want) {
		t.Fatalf("second check: %+v %v started %d times", res, err, len(f.started))
	}
	rec, _, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range want {
		if l, ok := rec.Find(id); !ok || l.State != Running {
			t.Fatalf("expected %q running, got %+v", id, l)
		}
	}

	if err := os.WriteFile(requestPath(dir, "docs"), []byte(testpath.InText(`{"version":1,"id":"docs","loop":"example-loop","route":"primary","repo":"/example/repo","base":"origin/main","branch":"lt/docs","requestedAt":"2030-01-02T03:04:05Z","prompt":"again"}`, "/example")), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err = StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, true))
	if err != nil || len(f.started) != len(want) || len(res) != 1 || !strings.Contains(res[0].Refused, "already exists") || checkedPendingCount(t, dir) != 0 {
		t.Fatalf("a request left behind for a recorded lane: %+v %v started %d", res, err, len(f.started))
	}
}

func TestAnUnconfirmedRequestedStartIsHeld(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	dir := t.TempDir()
	enableCodex(t, dir, 2, 10)
	RequestSpawn(codexRequest(t, dir, "docs"), now)
	f := &fakeSpawn{startErr: errors.New("wrapper did not confirm")}
	res, _ := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, true))
	if len(res) != 1 || res[0].Err == nil || checkedPendingCount(t, dir) != 0 {
		t.Fatalf("result %+v", res)
	}
	rec, _, _ := Load(dir)
	if l, _ := rec.Find("docs"); l.State != Unknown {
		t.Fatalf("state %q", l.State)
	}
	f.startErr = nil
	StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, true))
	if len(f.started) != 1 {
		t.Fatalf("an unknown lane was started again: %d", len(f.started))
	}
}

func TestARequestThatCannotStartIsRefusedAndShown(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	dir := t.TempDir()
	enableCodex(t, dir, 2, 2)
	r := codexRequest(t, dir, "docs")
	r.Route = "codex-b"
	if _, err := RequestSpawn(r, now); err != nil {
		t.Fatal(err)
	}
	RequestSpawn(codexRequest(t, dir, "tests"), now)
	f := &fakeSpawn{gitErr: errors.New("fatal: invalid reference")}
	res, _ := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, true))
	if len(res) != 2 || res[0].Refused == "" || res[1].Refused == "" || len(f.started) != 0 || checkedPendingCount(t, dir) != 0 {
		t.Fatalf("results %+v", res)
	}
	refused := Refusals(dir)
	if len(refused) != 2 || !strings.Contains(refused[0].Reason+refused[1].Reason, "no longer") {
		t.Fatalf("refusals %+v", refused)
	}
	if _, err := RequestSpawn(codexRequest(t, dir, "third"), now); !errors.Is(err, ErrCap) {
		t.Fatalf("refused requests did not count toward max-per-day: %v", err)
	}
	pruneRefusals(dir, now.Add(8*24*time.Hour))
	if rs := Refusals(dir); len(rs) != 0 {
		t.Fatalf("old refusals kept: %d", len(rs))
	}
}

func TestPendingRequestsRefusesWhatItCannotRead(t *testing.T) {
	for name, body := range map[string]string{
		"unknown field": `{"version":1,"id":"docs","loop":"example-loop","route":"primary","repo":"/r","base":"b","branch":"c","requestedAt":"2030-01-02T03:04:05Z","prompt":"p","extra":1}`,
		"other loop":    `{"version":1,"id":"docs","loop":"another-loop","route":"primary","repo":"/r","base":"b","branch":"c","requestedAt":"2030-01-02T03:04:05Z","prompt":"p"}`,
		"id mismatch":   `{"version":1,"id":"other","loop":"example-loop","route":"primary","repo":"/r","base":"b","branch":"c","requestedAt":"2030-01-02T03:04:05Z","prompt":"p"}`,
		"newer":         `{"version":2,"id":"docs","loop":"example-loop","route":"primary","repo":"/r","base":"b","branch":"c","requestedAt":"2030-01-02T03:04:05Z","prompt":"p"}`,
	} {
		dir := t.TempDir()
		os.MkdirAll(RequestsDir(dir), 0o700)
		os.WriteFile(requestPath(dir, "docs"), []byte(body), 0o600)
		good, bad, err := PendingRequests(dir, "example-loop")
		if err != nil || len(good) != 0 || len(bad) != 1 {
			t.Errorf("%s: good %d bad %+v err %v", name, len(good), bad, err)
		}
	}
}

func TestRequestsAreBoundedAndNeverJam(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	dir := t.TempDir()
	enableCodex(t, dir, 10, 100)
	other := codexRequest(t, dir, "elsewhere")
	other.Repo = testpath.Abs("/example/other-project")
	if _, err := RequestSpawn(other, now); err == nil || !strings.Contains(err.Error(), "own repositories") {
		t.Fatalf("another repository: %v", err)
	}
	for _, id := range []string{"requests", "refused"} {
		if _, err := RequestSpawn(codexRequest(t, dir, id), now); err == nil {
			t.Fatalf("reserved id %s accepted", id)
		}
		if _, err := Spawn(context.Background(), codexRequest(t, dir, id), (&fakeSpawn{}).deps(now)); err == nil {
			t.Fatalf("reserved id %s spawned", id)
		}
	}

	if _, err := RequestSpawn(codexRequest(t, dir, "stale"), now); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(requestPath(dir, "raw"), []byte(testpath.InText(`{"version":1,"id":"raw","loop":"example-loop","route":"primary","repo":"/example/other-project","base":"origin/main","branch":"lt/raw","requestedAt":"2030-01-03T02:04:05Z","prompt":"p"}`, "/example")), 0o600)
	os.WriteFile(requestPath(dir, "broken"), []byte("not json"), 0o600)
	os.Symlink(requestPath(dir, "stale"), requestPath(dir, "linked"))
	if err := syscallMkfifo(requestPath(dir, "fifo")); err != nil {
		t.Logf("FIFO case not run: %v", err)
	}
	if _, err := RequestSpawn(codexRequest(t, dir, "fresh"), now.Add(23*time.Hour)); err != nil {
		t.Fatal(err)
	}
	f := &fakeSpawn{}
	done := make(chan []Started, 1)
	go func() {
		res, _ := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now.Add(25*time.Hour), true))
		done <- res
	}()
	var res []Started
	select {
	case res = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("a racing request file blocked the check")
	}
	why := map[string]string{}
	for _, r := range res {
		why[r.ID] = r.Refused
	}
	if len(f.started) != 1 || why["fresh"] != "" || !strings.Contains(why["stale"], "expired") || !strings.Contains(why["raw"], "own repositories") || why["broken"] == "" || why["linked"] == "" {
		t.Fatalf("started %d, results %+v", len(f.started), why)
	}
	if n := checkedPendingCount(t, dir); n != 0 {
		t.Fatalf("%d entries left in the request folder", n)
	}

	jam := t.TempDir()
	enableCodex(t, jam, 3, 500)
	os.MkdirAll(RefusedDir(jam), 0o700)
	for i := 0; i < 60; i++ {
		r := Refusal{Version: RequestVersion, ID: fmt.Sprintf("old-%d", i), Reason: "example", RefusedAt: now.Add(-8 * 24 * time.Hour)}
		b, _ := json.Marshal(r)
		os.WriteFile(filepath.Join(RefusedDir(jam), r.ID+".json"), b, 0o600)
	}
	if _, err := RequestSpawn(codexRequest(t, jam, "after-jam"), now); err != nil {
		t.Fatalf("old refusals jammed the request path: %v", err)
	}
	StartRequested(context.Background(), jam, "example-loop", codexResolver, startDeps(&fakeSpawn{}, now, true))
	if rs := Refusals(jam); len(rs) != 0 {
		t.Fatalf("%d old refusals kept", len(rs))
	}
}

func requestPath(stateDir, id string) string {
	return filepath.Join(RequestsDir(stateDir), id+requestSuffix)
}

func TestTheRequestFolderIsMadeByAPersonOrTheSupervisor(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	dir := t.TempDir()
	if err := Enable(dir, 2, 10, "codex"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(Dir(dir), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(Dir(dir), 0o700) })
	if _, err := RequestSpawn(codexRequest(t, dir, "docs"), now); !errors.Is(err, ErrNoRequestFolder) {
		t.Fatalf("a coordinator that cannot create the folder: %v", err)
	}
	os.Chmod(Dir(dir), 0o700)
	if err := EnsureRequestsDir(dir); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(RequestsDir(dir)); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Fatalf("request folder: %v %v", fi, err)
	}
	os.Chmod(Dir(dir), 0o500)
	if _, err := RequestSpawn(codexRequest(t, dir, "docs"), now); err != nil {
		t.Fatalf("a coordinator that can write only the request folder: %v", err)
	}
	os.Chmod(Dir(dir), 0o700)
	link := t.TempDir()
	os.Remove(RequestsDir(link))
	os.MkdirAll(Dir(link), 0o700)
	os.Symlink(t.TempDir(), RequestsDir(link))
	if err := EnsureRequestsDir(link); err == nil {
		t.Fatal("a symlinked request folder was accepted")
	}
}

func TestARequestCannotOutliveItsBoundByItsOwnDate(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	raw := func(dir, id string, at time.Time) {
		r := SpawnRequest{Version: RequestVersion, ID: id, Loop: "example-loop", Route: "primary", Repo: exampleRepo, Base: "origin/main", Branch: "lt/" + id, RequestedAt: at, Prompt: "Fictional brief."}
		b, _ := json.Marshal(r)
		os.WriteFile(requestPath(dir, id), b, 0o600)
	}
	dir := t.TempDir()
	enableCodex(t, dir, 3, 10)
	raw(dir, "future", now.Add(365*24*time.Hour))
	f := &fakeSpawn{}
	res, _ := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, true))
	if len(f.started) != 0 || len(res) != 1 || !strings.Contains(res[0].Refused, "dated in the future") {
		t.Fatalf("a future-dated request: %+v started %d", res, len(f.started))
	}

	dir = t.TempDir()
	enableCodex(t, dir, 3, 10)
	raw(dir, "redated", now)
	StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, false))
	later := now.Add(25 * time.Hour)
	raw(dir, "redated", later.Add(-time.Hour))
	res, _ = StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, later, true))
	if len(f.started) != 0 || len(res) != 1 || !strings.Contains(res[0].Refused, "first seeing it") {
		t.Fatalf("a request redated to stay fresh: %+v started %d", res, len(f.started))
	}
}

func TestStartRequestedPassesTheOwnFoldersSetting(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	route := config.Agent{Adapter: "claude", Provider: "claude-code", Claude: &config.Claude{CLI: "/example/bin/claude", ExtraArgs: []string{"--add-dir", "/example/notes"}}}
	resolver := func(string) (config.Agent, bool) { return route, true }
	for _, own := range []bool{false, true} {
		dir := t.TempDir()
		if err := Enable(dir, 2, 4, "claude-code"); err != nil {
			t.Fatal(err)
		}
		if err := EnsureRequestsDir(dir); err != nil {
			t.Fatal(err)
		}
		r := spawnRequest(t, dir, "docs")
		r.Agent, r.AllowedRepos = route, []string{exampleRepo}
		if _, err := RequestSpawn(r, now); err != nil {
			t.Fatal(err)
		}
		f := &fakeSpawn{}
		d := startDeps(f, now, true)
		d.OwnFolders = own
		if _, err := StartRequested(context.Background(), dir, "example-loop", resolver, d); err != nil || len(f.started) != 1 {
			t.Fatalf("own %t: %v started %d", own, err, len(f.started))
		}
		if kept := strings.Contains(strings.Join(f.started[0].Claude.ExtraArgs, " "), "--add-dir"); kept == own {
			t.Fatalf("own %t: lane args %v", own, f.started[0].Claude.ExtraArgs)
		}
	}
}

func TestAmbiguousLaneRequestsNeverStart(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	for name, change := range map[string]func(string) string{
		"second-object":     func(s string) string { return s + `{"action":"await-user"}` },
		"trailing-garbage":  func(s string) string { return s + "!" },
		"duplicate":         func(s string) string { return `{"route":"other",` + s[1:] },
		"escaped-duplicate": func(s string) string { return `{"r\u006fute":"other",` + s[1:] },
		"case-alias":        func(s string) string { return strings.Replace(s, `"route"`, `"Route"`, 1) },
		"null":              func(s string) string { return strings.Replace(s, `"route":"primary"`, `"route":null`, 1) },
		"unknown":           func(s string) string { return `{"operation":"example",` + s[1:] },
		"invalid-utf8":      func(s string) string { return strings.Replace(s, `"prompt":"`, `"prompt":"`+"\xff", 1) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			enableCodex(t, dir, 3, 10)
			for _, id := range []string{"mixed", "valid"} {
				req, err := RequestSpawn(codexRequest(t, dir, id), now)
				if err != nil {
					t.Fatal(err)
				}
				data, err := json.Marshal(req)
				if err != nil {
					t.Fatal(err)
				}
				body := string(data) + " \r\n\t"
				if id == "mixed" {
					body = change(body)
				}
				if err := os.WriteFile(requestPath(dir, id), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			good, bad, err := PendingRequests(dir, "example-loop")
			if err != nil || len(good) != 1 || good[0].ID != "valid" || len(bad) != 1 || bad[0].Name != "mixed.json" {
				t.Errorf("pending: %d valid, %d invalid, error %v", len(good), len(bad), err)
			}
			f := &fakeSpawn{}
			res, err := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, true))
			if err != nil || len(res) != 2 || len(f.started) != 1 || f.started[0].Codex.Workdir != filepath.Join(LaneDir(dir, "valid"), worktreeName) {
				t.Fatalf("started %d, results %+v, error %v", len(f.started), res, err)
			}
			if refused := Refusals(dir); len(refused) != 1 || refused[0].ID != "mixed" || checkedPendingCount(t, dir) != 0 {
				t.Fatal("expected one refusal and an empty queue")
			}
			again, err := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, true))
			if err != nil || len(again) != 0 || len(f.started) != 1 {
				t.Fatal("replayed a drained request", err)
			}
		})
	}
}

func checkedPendingCount(t *testing.T, dir string) int {
	t.Helper()
	n, err := PendingCount(dir)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRequestDirectoryOverflow(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	enableCodex(t, dir, 2, 10)
	q := RequestsDir(dir)
	if _, e := RequestSpawn(codexRequest(t, dir, "original"), now); e != nil {
		t.Fatal(e)
	}
	for i := 1; i <= maxDirEntries; i++ {
		if i == maxDirEntries {
			good, bad, e := PendingRequests(dir, "example-loop")
			if e != nil || len(good) != 1 || len(bad) != 0 || checkedPendingCount(t, dir) != 1 {
				t.Fatal("exact bound", e)
			}
		}
		if e := os.WriteFile(filepath.Join(q, fmt.Sprintf(".tmp-example-%04d", i)), nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	good, bad, e := PendingRequests(dir, "example-loop")
	if e == nil || len(good)+len(bad) != 0 {
		t.Error("overflow reported a complete listing", len(good), len(bad), e)
	}
	if _, e := RequestSpawn(codexRequest(t, dir, "new"), now); e == nil {
		t.Error("accepted request under incomplete scan")
	}
	f := &fakeSpawn{}
	started, e := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, true))
	if e == nil || len(started) != 0 || len(f.started) != 0 {
		t.Error("processed partial queue", len(f.started), e)
	}
	if _, e := os.Stat(requestPath(dir, "original")); e != nil {
		t.Error("lost original")
	}

	if _, err := PendingCount(dir); !errors.Is(err, errRequestOverflow) {
		t.Fatal("overflow count", err)
	}
	if err := os.Remove(filepath.Join(q, ".tmp-example-0001")); err != nil {
		t.Fatal(err)
	}
	started, e = StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, true))
	if e != nil || len(started) != 1 || len(f.started) != 1 {
		t.Fatal("did not recover", e)
	}
}

func TestStopRefusesVisibleRequestsOnOverflow(t *testing.T) {
	dir := t.TempDir()
	enableCodex(t, dir, 3, 10)
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, id := range []string{"first", "second"} {
		if _, err := RequestSpawn(codexRequest(t, dir, id), now); err != nil {
			t.Fatal(err)
		}
	}
	q := RequestsDir(dir)
	for i := range maxDirEntries - 1 {
		if err := os.WriteFile(filepath.Join(q, fmt.Sprintf(".tmp-stop-%04d", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	res, err := RefusePending(dir, "example-loop", now, "stopped")
	if !errors.Is(err, errRequestOverflow) || len(res) < 1 {
		t.Fatalf("visible refusals %v %v", res, err)
	}
	rest, err := RefusePending(dir, "example-loop", now, "stopped")
	if err != nil || len(rest)+len(res) != 2 || checkedPendingCount(t, dir) != 0 || len(Refusals(dir)) != 2 {
		t.Fatal("stop failed to drain requests", err)
	}
}

func TestAdmissionReservesLastRequestEntry(t *testing.T) {
	dir := t.TempDir()
	enableCodex(t, dir, 10, 20)
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	q := RequestsDir(dir)
	for i := range maxDirEntries - 1 {
		if err := os.WriteFile(filepath.Join(q, fmt.Sprintf(".tmp-full-%04d", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := RequestSpawn(codexRequest(t, dir, "last"), now); err != nil {
		t.Fatal(err)
	}
	if _, err := RequestSpawn(codexRequest(t, dir, "excess"), now); err == nil {
		t.Fatal("admitted beyond scan limit")
	}
	if n := checkedPendingCount(t, dir); n != 1 {
		t.Fatal("last entry not visible", n)
	}
	if err := os.Remove(requestPath(dir, "last")); err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	results := make(chan error, 4)
	for i := range cap(results) {
		r := codexRequest(t, dir, fmt.Sprintf("lane-%d", i))
		go func() { <-ready; _, err := RequestSpawn(r, now); results <- err }()
	}
	close(ready)
	accepted := 0
	for range cap(results) {
		if err := <-results; err == nil {
			accepted++
		} else if !errors.Is(err, errRequestOverflow) && !errors.Is(err, ErrCap) {
			t.Error(err)
		}
	}
	if n := checkedPendingCount(t, dir); n != accepted || n > 1 {
		t.Fatal("more requests than available space", n, accepted)
	}
	if accepted == 0 {
		if _, err := RequestSpawn(codexRequest(t, dir, "retry"), now); err != nil {
			t.Fatal("capacity did not recover", err)
		}
	}
}

func TestAdmissionSurvivesAScanInterruptedByAnotherRequest(t *testing.T) {
	dir := t.TempDir()
	enableCodex(t, dir, 10, 20)
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	for i := range maxDirEntries - 1 {
		if err := os.WriteFile(filepath.Join(RequestsDir(dir), fmt.Sprintf(".tmp-full-%04d", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	firstRequest, secondRequest := codexRequest(t, dir, "first"), codexRequest(t, dir, "second")
	staged, contended := make(chan struct{}), make(chan struct{})
	link, secondDone, firstDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var firstErr error
	firstReads := 0
	first := requestSteps{
		read: func(f *os.File, limit int) ([]string, error) {
			names, err := f.Readdirnames(limit)
			if firstReads++; firstReads == 2 {
				close(staged)
				<-link
			}
			return names, err
		},
		wait: func() bool {
			close(contended)
			<-secondDone
			return true
		},
	}
	overlapped := false
	secondReads := 0
	second := requestSteps{
		read: func(f *os.File, limit int) ([]string, error) {
			names, err := f.Readdirnames(limit)
			secondReads++
			if secondReads == 1 {
				go func() {
					defer close(firstDone)
					_, firstErr = requestSpawn(firstRequest, now, first)
				}()
				select {
				case <-staged:
					overlapped = true
				case <-contended:
				case <-firstDone:
				}
				return names, err
			}
			if !overlapped {
				return names, err
			}
			close(link)
			<-firstDone
			after, readErr := os.ReadDir(f.Name())
			if readErr != nil {
				return nil, readErr
			}
			present := make(map[string]bool, len(after))
			for _, e := range after {
				present[e.Name()] = true
			}
			return slices.DeleteFunc(names, func(n string) bool { return !present[n] }), err
		},
		wait: func() bool { return false },
	}
	_, secondErr := requestSpawn(secondRequest, now, second)
	close(secondDone)
	if secondReads == 0 {
		t.Fatalf("the second request ended before it read the folder, so the first never started: %v", secondErr)
	}
	<-firstDone
	if n, err := PendingCount(dir); err != nil || n != 1 {
		t.Fatalf("%d pending, scan %v; first %v, second %v", n, err, firstErr, secondErr)
	}
	if secondErr != nil || !errors.Is(firstErr, ErrCap) {
		t.Fatalf("first %v, second %v", firstErr, secondErr)
	}
}

func TestHeldRequestLockDoesNotHangTheCaller(t *testing.T) {
	dir := t.TempDir()
	enableCodex(t, dir, 2, 4)
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	held, err := lock.AcquireNamed(RequestsDir(dir), RequestLockName)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	steps := requestSteps{read: (*os.File).Readdirnames, wait: waitUpTo(2 * requestLockRetry)}
	if _, err := requestSpawn(codexRequest(t, dir, "docs"), now, steps); !errors.Is(err, ErrRequestBusy) {
		t.Fatal(err)
	}
	if n := checkedPendingCount(t, dir); n != 0 {
		t.Fatal("a busy call wrote a request", n)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := RequestSpawn(codexRequest(t, dir, "docs"), now); err != nil {
		t.Fatal(err)
	}
}

func TestRequestLockIsNeverARequest(t *testing.T) {
	dir := t.TempDir()
	enableCodex(t, dir, 2, 4)
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	if _, err := RequestSpawn(codexRequest(t, dir, "docs"), now); err != nil {
		t.Fatal(err)
	}
	f := &fakeSpawn{}
	res, err := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, true))
	if err != nil || len(res) != 1 || len(f.started) != 1 || len(Refusals(dir)) != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	path := filepath.Join(RequestsDir(dir), requestLockFile)
	if _, err := os.Lstat(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := RequestSpawn(codexRequest(t, dir, "tests"), now); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatal(err)
	}
}
