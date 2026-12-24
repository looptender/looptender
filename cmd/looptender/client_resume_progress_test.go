package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

func TestClientResumeNamesWhereTheProgressLimitIsRenewed(t *testing.T) {
	for goos, want := range map[string]string{
		"windows": "the time without Git progress was not renewed: only a person's Resume renews it, and on Windows only from the paired Telegram chat",
		"darwin":  "the time without Git progress was not renewed: only a person's Resume renews it, from an ordinary terminal outside BB or in Looptender Studio",
		"linux":   "the time without Git progress was not renewed: only a person's Resume renews it, from an ordinary terminal outside BB or in Looptender Studio",
	} {
		if got := progressNotRenewed(goos); got != want {
			t.Errorf("%s: %q", goos, got)
		}
	}
}

func TestClientResumeFromTelegramRenewsTheProgressLimit(t *testing.T) {
	for _, name := range completionMarkers {
		t.Setenv(name, "unset-by-test")
		os.Unsetenv(name)
	}
	cfgPath := registryConfig(t)
	body, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	repository := t.TempDir()
	body = append(body, fmt.Sprintf("  progress: {repositories: [%q]}\n  limits: {no_progress_timeout: 1h}\n", repository)...)
	if err := os.WriteFile(cfgPath, body, 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "registry")
	if code, out, errs := registryRun(t, dir, "add", "-c", cfgPath); code != exitOK {
		t.Fatal(out, errs)
	}
	f, err := registry.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	entry, now := f.Entries[0], time.Now().UTC()
	held := control.File{Enabled: true, AwaitingUser: true}
	if err := control.Save(entry.StateDir, held); err != nil {
		t.Fatal(err)
	}
	first, err := state.ObserveProgress(entry.StateDir, nil, "example-sources", "example-fingerprint", now.Add(-2*time.Hour), false)
	if err != nil {
		t.Fatal(err)
	}
	spent, err := state.ObserveProgress(entry.StateDir, &first, "example-sources", "example-fingerprint", now.Add(-time.Minute), false)
	if err != nil || !spent.Reached(now, time.Hour) {
		t.Fatalf("%+v %v", spent, err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		said, err := renewProgressLimit(cfg, held, replyByPerson, now)
		if err != nil || !strings.Contains(said, "only from the paired Telegram chat") {
			t.Fatalf("terminal resume: %q %v", said, err)
		}
		if p, err := state.LoadProgress(entry.StateDir); err != nil || !p.Reached(now, time.Hour) {
			t.Fatalf("a terminal resume renewed the limit: %+v %v", p, err)
		}
	}
	resume := func(op, ticket string) clientResumeReport {
		r, code := clientResume(context.Background(), dir, entry.ID, op, ticket, false, "", "telegram", "", time.Now, nil, false)
		if code != exitOK {
			t.Fatalf("%s: %d %+v", op, code, r)
		}
		return r
	}
	resume("resume", resume("prepare-resume", "").Ticket)
	p, err := state.LoadProgress(entry.StateDir)
	if err != nil || p.Reached(time.Now(), time.Hour) || p.TimeoutStart().Before(now) {
		t.Fatalf("not renewed: %+v %v", p, err)
	}
	if ctl, err := control.Load(entry.StateDir); err != nil || ctl.AwaitingUser {
		t.Fatalf("still held: %+v %v", ctl, err)
	}
}
