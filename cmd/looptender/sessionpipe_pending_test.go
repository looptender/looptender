package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/report"
)

func TestSessionpipePendingCommandFences(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("supported native mode only")
	}
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			w.Write([]byte(`{"protocol":[1],"max_tier":0,"capabilities":["events"],"auth":["bearer"],"endpoints":{"events":"/events"}}`))
			return
		}
		posts++
		w.WriteHeader(401)
	}))
	defer srv.Close()
	t.Setenv("KEEPGOING_WEBHOOK_URL", srv.URL)
	t.Setenv("KEEPGOING_WEBHOOK_SECRET", "fictional-token")
	path, _ := sessionResetFixture(t, func(s string) string {
		return strings.Replace(s, "state_dir: state", "state_dir: state\n  report: {format: sessionpipe, scheme: bearer, delivery: pending, events: [all]}", 1)
	})
	cfg, e := config.Load(path)
	if e != nil {
		t.Fatal(e)
	}
	dir := cfg.Loop.StateDir
	if code, _, _ := runKeepgoing("await-user", "-c", path); code != 0 {
		t.Fatal("hold setup")
	}
	ctl := filepath.Join(dir, control.FileName)
	before, _ := os.ReadFile(ctl)
	// Missing physical state/gate refuses before a receiver is queried.
	if code, _, _ := runKeepgoing("report", "flush", "-c", path); code == 0 {
		t.Fatal("missing stream flush")
	}
	os.WriteFile(filepath.Join(dir, "sessionpipe.json"), []byte(`{"version":1,"id":"00112233445566778899aabbccddeeff","next":1}`), 0600)
	os.WriteFile(filepath.Join(dir, report.SessionpipeGateFile), []byte(`{"version":1,"status":"ready"}`), 0600)
	if code, _, _ := runKeepgoing("report", "test", "-c", path); code == 0 || posts != 1 {
		t.Fatalf("expected 401 %d", posts)
	}
	journal, _ := os.ReadFile(filepath.Join(dir, "sessionpipe.json"))
	var j map[string]any
	json.Unmarshal(journal, &j)
	if j["version"] != float64(2) {
		t.Fatal("did not upgrade")
	}
	if code, out, errs := runKeepgoing("status", "-c", path); code != 0 || !strings.Contains(out, "authentication_required") {
		t.Fatalf("journal status %d %s %s", code, out, errs)
	}
	if code, _, _ := runKeepgoing("report", "flush", "-c", path); code == 0 || posts != 1 {
		t.Fatal("401 block")
	}
	if code, _, errs := runKeepgoing("report", "resume", "-c", path); code != 0 || posts != 1 {
		t.Fatal(errs)
	}
	// Tick contention wins over flush and its network work.
	l, e := lock.Acquire(dir)
	if e != nil {
		t.Fatal(e)
	}
	if code, _, _ := runKeepgoing("report", "flush", "-c", path); code == 0 || posts != 1 {
		t.Fatal("tick fence")
	}
	l.Release()
	// Inherited BB caller identity must match current owner before any attempt.
	t.Setenv("BB_THREAD_ID", "thr_fictional_unbound")
	if code, _, _ := runKeepgoing("report", "flush", "-c", path); code == 0 || posts != 1 {
		t.Fatal("owner fence")
	}
	after, _ := os.ReadFile(ctl)
	if !bytes.Equal(before, after) {
		t.Fatal("report operations changed loop controls")
	}
}
func TestSessionpipePendingUnsupportedCommand(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		return
	}
	path, _ := sessionResetFixture(t, func(s string) string {
		return strings.Replace(s, "state_dir: state", "state_dir: state\n  report: {format: sessionpipe, scheme: bearer, delivery: pending}", 1)
	})
	cfg, e := config.Load(path)
	if e != nil {
		t.Fatal(e)
	}
	os.RemoveAll(cfg.Loop.StateDir)
	for _, sub := range []string{"flush", "resume"} {
		if code, _, _ := runKeepgoing("report", sub, "-c", path); code == 0 {
			t.Fatal("unsupported succeeded")
		}
		if _, e := os.Stat(cfg.Loop.StateDir); !os.IsNotExist(e) {
			t.Fatal("unsupported command created runtime state")
		}
	}
}
