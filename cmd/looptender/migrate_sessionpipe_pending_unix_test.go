//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/report"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestMigrateSessionpipePendingRefusalAndPreservation(t *testing.T) {
	h := newMigrateHome(t)
	dir := h.inside.StateDir
	// Construct a real v2 journal through production reporting, then retain an
	// interrupted stage plus a restrictive legacy gate through the move.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			w.Write([]byte(`{"protocol":[1],"max_tier":0,"capabilities":["events"],"auth":["bearer"],"endpoints":{"events":"/events"}}`))
			return
		}
		w.WriteHeader(401)
	}))
	defer srv.Close()
	t.Setenv("FICTIONAL_MIGRATE_URL", srv.URL)
	t.Setenv("FICTIONAL_MIGRATE_TOKEN", "fictional-token")
	if e := os.WriteFile(filepath.Join(dir, "sessionpipe.json"), []byte(`{"version":1,"id":"00112233445566778899aabbccddeeff","next":1}`), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, report.SessionpipeGateFile), []byte(`{"version":1,"status":"ready"}`), 0600); e != nil {
		t.Fatal(e)
	}
	reporter, e := report.NewRecorded(config.Report{Format: "sessionpipe", Scheme: "bearer", Delivery: "pending", URLEnv: "FICTIONAL_MIGRATE_URL", SecretEnv: "FICTIONAL_MIGRATE_TOKEN", Events: []string{"all"}, Timeout: config.Duration{Duration: time.Second}}, dir)
	if e != nil {
		t.Fatal(e)
	}
	if e = reporter.Report(context.Background(), report.Event{Type: "error"}); e == nil {
		t.Fatal("fixture must retain401")
	}
	journal, e := os.ReadFile(filepath.Join(dir, "sessionpipe.json"))
	if e != nil || !bytes.Contains(journal, []byte(`"auth":true`)) {
		t.Fatal("real pending record absent")
	}
	records := map[string][]byte{"sessionpipe.json": journal, report.SessionpipeGateFile: []byte(`{"version":1,"status":"pending"}`), ".sessionpipe.pending-stage": []byte("fictional interrupted stage")}
	for name, b := range records {
		if e := os.WriteFile(filepath.Join(dir, name), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	reportLock, e := lock.AcquireNamed(dir, report.SessionpipeLock)
	if e != nil {
		t.Fatal(e)
	}
	// delivery sorts before sessionpipe in migration's traversal. It must unwind
	// its earlier hold when it meets the busy report lock, not wait/deadlock.
	d, e := lock.AcquireNamed(dir, "delivery")
	if e != nil {
		t.Fatal(e)
	}
	d.Release()
	before := h.tree(t)
	for _, args := range [][]string{nil, {"--apply"}} {
		code, out, _ := migrateRun(t, args...)
		if code != exitFailed || out.Outcome != "refused" {
			t.Fatalf("busy %+v", out)
		}
		if !reflect.DeepEqual(before, h.tree(t)) {
			t.Fatal("busy migration moved files")
		}
		d, e = lock.AcquireNamed(dir, "delivery")
		if e != nil {
			t.Fatal("delivery hold leaked")
		}
		d.Release()
	}
	reportLock.Release()
	code, out, text := migrateRun(t, "--apply")
	if code != 0 || out.Outcome != "done" {
		t.Fatalf("%d %+v %s", code, out, text)
	}
	moved := filepath.Join(h.config, "looptender", "loops", "example-inside", "state")
	if e := report.ResumeSessionpipePending(moved); e == nil {
		t.Fatal("migration silently recovered unknown stage/gate")
	}
	for name, want := range records {
		b, e := os.ReadFile(filepath.Join(moved, name))
		if e != nil || !bytes.Equal(b, want) {
			t.Fatalf("record %s changed %s %v", name, b, e)
		}
	}
}
