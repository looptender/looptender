package nativelane

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seenStates(now time.Time) map[string]func(*testing.T, string) {
	write := func(body string) func(*testing.T, string) {
		return func(t *testing.T, path string) {
			t.Helper()
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	at := now.UTC().Format(time.RFC3339)
	return map[string]func(*testing.T, string){
		"absent":        func(*testing.T, string) {},
		"empty":         write(""),
		"cut in half":   write(`{"version":1,"seen":{"docs":"2030-`),
		"not JSON":      write("not json"),
		"newer version": write(`{"version":2,"seen":{"docs":"` + at + `"}}`),
		"oversized":     write(`{"version":1,"seen":{"docs":"` + at + `"}}` + strings.Repeat(" ", 64<<10)),
		"unreadable": func(t *testing.T, path string) {
			t.Helper()
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		},
	}
}

func writeRequest(t *testing.T, dir, id string, at time.Time) {
	t.Helper()
	b, err := json.Marshal(SpawnRequest{Version: RequestVersion, ID: id, Loop: "example-loop", Route: "primary", Repo: "/example/repo", Base: "origin/main", Branch: "lt/" + id, RequestedAt: at, Prompt: "Fictional brief."})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(requestPath(dir, id), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func putSeen(t *testing.T, dir string, put func(*testing.T, string)) {
	t.Helper()
	path := filepath.Join(Dir(dir), seenName)
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	put(t, path)
}

func TestADamagedSeenRecordNeverStartsALaneTwice(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	for name, put := range seenStates(now) {
		for _, outcome := range []string{Running, Unknown} {
			t.Run(name+"/"+outcome, func(t *testing.T) {
				dir := t.TempDir()
				enableCodex(t, dir, 3, 10)
				f := &fakeSpawn{}
				if outcome == Unknown {
					f.startErr = context.DeadlineExceeded
				}
				check := func() []Started {
					t.Helper()
					putSeen(t, dir, put)
					res, err := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, true))
					if err != nil {
						t.Fatal(err)
					}
					return res
				}
				writeRequest(t, dir, "docs", now)
				if res := check(); len(res) != 1 || res[0].Refused != "" || len(f.started) != 1 {
					t.Fatalf("first start: %+v started %d", res, len(f.started))
				}
				f.startErr = nil
				if res := check(); len(res) != 0 || len(f.started) != 1 {
					t.Fatalf("next check: %+v started %d", res, len(f.started))
				}
				writeRequest(t, dir, "docs", now)
				if res := check(); len(res) != 1 || !strings.Contains(res[0].Refused, "already exists") || len(f.started) != 1 {
					t.Fatalf("the same request again: %+v started %d", res, len(f.started))
				}
				if res := check(); len(res) != 0 || len(f.started) != 1 || len(Refusals(dir)) != 1 {
					t.Fatalf("a refusal was repeated: %+v started %d", res, len(f.started))
				}
				rec, _, err := Load(dir)
				if l, ok := rec.Find("docs"); err != nil || !ok || l.State != outcome || len(rec.Lanes) != 1 {
					t.Fatalf("lanes %+v, error %v", rec.Lanes, err)
				}
			})
		}
	}
}

func TestADamagedSeenRecordKeepsTheRequestsOwnDateLimit(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	for name, put := range seenStates(now) {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			enableCodex(t, dir, 3, 10)
			writeRequest(t, dir, "docs", now)
			putSeen(t, dir, put)
			f := &fakeSpawn{}
			res, err := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now.Add(RequestTTL), true))
			if err != nil || len(f.started) != 0 || len(res) != 1 || !strings.Contains(res[0].Refused, "expired") {
				t.Fatalf("results %+v, started %d, error %v", res, len(f.started), err)
			}
		})
	}
}

func TestLosingTheSeenRecordOnlyRestartsTheFirstSightingLimit(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	later := now.Add(RequestTTL + time.Hour)
	states := seenStates(now)
	states["intact"] = nil
	for name, put := range states {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			enableCodex(t, dir, 3, 10)
			f := &fakeSpawn{}
			writeRequest(t, dir, "docs", now)
			if _, err := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, now, false)); err != nil {
				t.Fatal(err)
			}
			writeRequest(t, dir, "docs", later.Add(-time.Hour))
			want := 0
			if put != nil {
				putSeen(t, dir, put)
				want = 1
			}
			for range 2 {
				if _, err := StartRequested(context.Background(), dir, "example-loop", codexResolver, startDeps(f, later, true)); err != nil {
					t.Fatal(err)
				}
			}
			if len(f.started) != want {
				t.Fatalf("started %d, want %d", len(f.started), want)
			}
		})
	}
}
