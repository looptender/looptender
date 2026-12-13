package nativelane

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

func codexRequest(t *testing.T, dir, id string) Request {
	r := spawnRequest(t, dir, id)
	r.Agent = codexRoute("workspace-write")
	return r
}

func startDeps(f *fakeSpawn, now time.Time, admitted bool) StartDeps {
	return StartDeps{Deps: f.deps(now), Admitted: func() bool { return admitted }, SpentUntil: func(string) time.Time { return time.Time{} }}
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
	Enable(dir, 2, 3, "codex")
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
	if n := PendingCount(dir); n != 0 {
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
	Enable(dir, 3, 10, "codex")
	for _, id := range []string{"docs", "tests"} {
		if _, err := RequestSpawn(codexRequest(t, dir, id), now); err != nil {
			t.Fatal(err)
		}
	}
	f := &fakeSpawn{}
	if res, err := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, false)); err != nil || len(res) != 0 || len(f.started) != 0 || PendingCount(dir) != 2 {
		t.Fatalf("started under load: %+v %v", res, err)
	}
	res, err := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, true))
	if err != nil || len(res) != 2 || len(f.started) != 2 || PendingCount(dir) != 0 {
		t.Fatalf("start: %+v %v started %d", res, err, len(f.started))
	}
	if c := f.started[0].Codex; c.Workdir == "" || c.AddDirs[0] != OutDir(dir, "docs") {
		t.Fatalf("lane agent %+v", c)
	}
	StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, true))
	if len(f.started) != 2 {
		t.Fatalf("started %d times", len(f.started))
	}
	rec, _, _ := Load(dir)
	if l, _ := rec.Find("docs"); l.State != Running {
		t.Fatalf("lane %+v", l)
	}

	os.WriteFile(requestPath(dir, "docs"), []byte(`{"version":1,"id":"docs","loop":"example-loop","route":"primary","repo":"/example/repo","base":"origin/main","branch":"lt/docs","requestedAt":"2030-01-02T03:04:05Z","prompt":"again"}`), 0o600)
	res, _ = StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, true))
	if len(f.started) != 2 || len(res) != 1 || !strings.Contains(res[0].Refused, "already exists") || PendingCount(dir) != 0 {
		t.Fatalf("a request left behind for a recorded lane: %+v started %d", res, len(f.started))
	}
}

func TestAnUnconfirmedRequestedStartIsHeld(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	dir := t.TempDir()
	Enable(dir, 2, 10, "codex")
	RequestSpawn(codexRequest(t, dir, "docs"), now)
	f := &fakeSpawn{startErr: errors.New("wrapper did not confirm")}
	res, _ := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, true))
	if len(res) != 1 || res[0].Err == nil || PendingCount(dir) != 0 {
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
	Enable(dir, 2, 2, "codex")
	r := codexRequest(t, dir, "docs")
	r.Route = "codex-b"
	if _, err := RequestSpawn(r, now); err != nil {
		t.Fatal(err)
	}
	RequestSpawn(codexRequest(t, dir, "tests"), now)
	f := &fakeSpawn{gitErr: errors.New("fatal: invalid reference")}
	res, _ := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, true))
	if len(res) != 2 || res[0].Refused == "" || res[1].Refused == "" || len(f.started) != 0 || PendingCount(dir) != 0 {
		t.Fatalf("results %+v", res)
	}
	refused, _ := Refusals(dir)
	if len(refused) != 2 || !strings.Contains(refused[0].Reason+refused[1].Reason, "no longer") {
		t.Fatalf("refusals %+v", refused)
	}
	if _, err := RequestSpawn(codexRequest(t, dir, "third"), now); !errors.Is(err, ErrCap) {
		t.Fatalf("refused requests did not count toward max-per-day: %v", err)
	}
	pruneRefusals(dir, now.Add(8*24*time.Hour))
	if rs, _ := Refusals(dir); len(rs) != 0 {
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
		if _, err := PendingRequests(dir, "example-loop"); !errors.Is(err, ErrRecord) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
