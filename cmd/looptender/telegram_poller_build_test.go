package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/lock"
)

func stubPollerBuild(t *testing.T, installed string) {
	t.Helper()
	oldInstalled, oldAlive, oldOwn := telegramInstalledDigest, telegramPollerAlive, telegramOwnDigest
	telegramInstalledDigest = func() string { return installed }
	telegramPollerAlive = func(pid int) bool { return pid == os.Getpid() }
	telegramOwnDigest = func() string { return "own-digest" }
	t.Cleanup(func() {
		telegramInstalledDigest, telegramPollerAlive, telegramOwnDigest = oldInstalled, oldAlive, oldOwn
	})
}

func writePollerBuild(t *testing.T, dir string, rec telegramPollerBuild) {
	t.Helper()
	b, _ := json.Marshal(rec)
	if err := os.WriteFile(filepath.Join(dir, telegramPollerBuildFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPollerStatusSaysRunningOnlyForThePollerOnTheInstalledBuild(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	stubPollerBuild(t, "installed-digest")
	if v := telegramPollerStatus(dir); v.State != pollerStopped {
		t.Fatalf("no lock = %+v", v)
	}
	held, err := lock.AcquireNamed(dir, telegramPollLock)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	now := time.Unix(1795000000, 0).UTC()
	for _, tc := range []struct {
		name      string
		rec       *telegramPollerBuild
		installed string
		want      string
		version   string
	}{
		{"no record, as from a build before this one", nil, "installed-digest", pollerOlder, ""},
		{"the installed build", &telegramPollerBuild{PID: os.Getpid(), Version: "main-0123456789ab", Digest: "installed-digest", StartedAt: now}, "installed-digest", pollerCurrent, "main-0123456789ab"},
		{"an older build", &telegramPollerBuild{PID: os.Getpid(), Version: "main-fedcba987654", Digest: "older-digest", StartedAt: now}, "installed-digest", pollerOlder, "main-fedcba987654"},
		{"a record left by a poller that exited", &telegramPollerBuild{PID: os.Getpid() + 100000, Version: "main-0123456789ab", Digest: "installed-digest", StartedAt: now}, "installed-digest", pollerOlder, ""},
		{"no digest recorded", &telegramPollerBuild{PID: os.Getpid(), Version: "dev", StartedAt: now}, "installed-digest", pollerOlder, "dev"},
		{"no digest recorded and the installed build cannot be read", &telegramPollerBuild{PID: os.Getpid(), Version: "dev", StartedAt: now}, "", pollerOlder, "dev"},
		{"the installed build cannot be read", &telegramPollerBuild{PID: os.Getpid(), Version: "main-0123456789ab", Digest: "installed-digest", StartedAt: now}, "", pollerOlder, "main-0123456789ab"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_ = os.Remove(filepath.Join(dir, telegramPollerBuildFile))
			if tc.rec != nil {
				writePollerBuild(t, dir, *tc.rec)
			}
			telegramInstalledDigest = func() string { return tc.installed }
			v := telegramPollerStatus(dir)
			if v.State != tc.want || v.Version != tc.version {
				t.Fatalf("status = %+v, want %s %q", v, tc.want, tc.version)
			}
			text := telegramPollerOlderText(v)
			if v.State == pollerOlder && (!strings.Contains(text, "older") || !strings.Contains(text, "start it again")) {
				t.Fatalf("older text = %q", text)
			}
		})
	}
}

func TestThePollerRecordsItsBuildAndRemovesOnlyItsOwnRecord(t *testing.T) {
	dir := t.TempDir()
	stubPollerBuild(t, "own-digest")
	now := time.Unix(1795000000, 0).UTC()
	done := recordTelegramPollerBuild(dir, now)
	info, err := os.Stat(filepath.Join(dir, telegramPollerBuildFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("record = %v %v", info, err)
	}
	rec, ok := readTelegramPollerBuild(dir)
	if !ok || rec.PID != os.Getpid() || rec.Digest != "own-digest" || rec.Version != version || !rec.StartedAt.Equal(now) {
		t.Fatalf("record = %+v %t", rec, ok)
	}
	done()
	if _, err := os.Stat(filepath.Join(dir, telegramPollerBuildFile)); !os.IsNotExist(err) {
		t.Fatalf("the poller's own record outlived it: %v", err)
	}
	done = recordTelegramPollerBuild(dir, now)
	writePollerBuild(t, dir, telegramPollerBuild{PID: os.Getpid() + 1, Version: "main-0123456789ab", Digest: "other", StartedAt: now})
	done()
	if rec, ok := readTelegramPollerBuild(dir); !ok || rec.PID != os.Getpid()+1 {
		t.Fatalf("a poller removed another poller's record: %+v %t", rec, ok)
	}
}

func TestTheRestartCommandMatchesHowThePollerRuns(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	old := telegramServiceGOOS
	t.Cleanup(func() { telegramServiceGOOS = old })
	for _, goos := range []string{"darwin", "linux"} {
		telegramServiceGOOS = goos
		if got := telegramPollerRestart(dir); got != "" {
			t.Fatalf("%s with no service file = %q", goos, got)
		}
		if text := telegramPollerOlderText(telegramPollerView{State: pollerOlder}); !strings.Contains(text, "stop the looptender telegram poll in its terminal (Ctrl-C) and start it again") {
			t.Fatalf("%s foreground text = %q", goos, text)
		}
		plan, err := telegramServiceFor(goos, home, telegramServiceUID(), "looptender", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(plan.File), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(plan.File, plan.Body, 0o600); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"darwin": "looptender telegram service install --dir " + dir, "linux": "systemctl --user restart " + plan.Target}[goos]
		if got := telegramPollerRestart(dir); got != want {
			t.Fatalf("%s restart = %q, want %q", goos, got, want)
		}
		if text := telegramPollerOlderText(telegramPollerView{State: pollerOlder, Restart: want, Version: "main-fedcba987654"}); text != "a poller from an older build (main-fedcba987654) is running; restart it on the installed build: "+want {
			t.Fatalf("%s text = %q", goos, text)
		}
	}
}

func TestARunningPollerReadsAsCurrentAndLeavesNoRecordBehind(t *testing.T) {
	const tok = "123456789:EXAMPLE_POLLER_BUILD_TOKEN"
	t.Setenv("HOME", t.TempDir())
	dir := setupPairedTelegramDir(t, tok, time.Now().UTC())
	stubPollerBuild(t, "own-digest")
	var during telegramPollerView
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/getUpdates") {
			during = telegramPollerStatus(dir)
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
	}))
	defer srv.Close()
	var out, errb bytes.Buffer
	if code := telegramCommand(env{ctx: context.Background(), stdout: &out, stderr: &errb}, []string{"poll", "--once", "--offline", "--dir", dir, "--registry", filepath.Join(t.TempDir(), "registry"), "--api-url", srv.URL, "--poll-wait", "1s"}); code != exitOK {
		t.Fatalf("poll: %d %s", code, errb.String())
	}
	if during.State != pollerCurrent || during.Version != version {
		t.Fatalf("status while polling = %+v", during)
	}
	if _, err := os.Stat(filepath.Join(dir, telegramPollerBuildFile)); !os.IsNotExist(err) {
		t.Fatalf("record after exit: %v", err)
	}
	if v := telegramPollerStatus(dir); v.State != pollerStopped {
		t.Fatalf("status after exit = %+v", v)
	}
}

func TestDoctorAndTheAwayChannelsLineNameAnOlderPoller(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	stubPollerBuild(t, "installed-digest")
	held, err := lock.AcquireNamed(dir, telegramPollLock)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	writePollerBuild(t, dir, telegramPollerBuild{PID: os.Getpid(), Version: "main-fedcba987654", Digest: "older-digest", StartedAt: time.Now().UTC()})
	var r doctorReport
	doctorTelegramPoller(&r, dir)
	if len(r.Checks) != 1 || r.Checks[0].Status != "warning" || !strings.Contains(r.Checks[0].Message, "older build (main-fedcba987654)") {
		t.Fatalf("doctor = %+v", r.Checks)
	}
	writePollerBuild(t, dir, telegramPollerBuild{PID: os.Getpid(), Version: "main-0123456789ab", Digest: "installed-digest", StartedAt: time.Now().UTC()})
	r = doctorReport{}
	doctorTelegramPoller(&r, dir)
	if len(r.Checks) != 1 || r.Checks[0].Status != "ok" {
		t.Fatalf("doctor on the installed build = %+v", r.Checks)
	}
	text := awayChannelsText([]awayChannelView{{Name: "Telegram", Poller: pollerOlder, version: "main-fedcba987654"}})
	if !strings.Contains(text, "Telegram (outgoing; a poller from an older build (main-fedcba987654) is running") {
		t.Fatalf("channels = %q", text)
	}
}
