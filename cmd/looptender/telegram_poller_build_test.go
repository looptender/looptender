package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/testaccess"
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
			if v.State == pollerOlder && (!strings.Contains(text, "different") || !strings.Contains(text, "start it again")) {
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
	testaccess.Private(t, filepath.Join(dir, telegramPollerBuildFile))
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
	installed := filepath.Join(t.TempDir(), "looptender")
	if err := os.WriteFile(installed, []byte("example"), 0o700); err != nil {
		t.Fatal(err)
	}
	oldGOOS, oldExe := telegramServiceGOOS, telegramInstalledExecutable
	t.Cleanup(func() { telegramServiceGOOS, telegramInstalledExecutable = oldGOOS, oldExe })
	telegramInstalledExecutable = func() string { return installed }
	write := func(goos, exe string, extra ...string) {
		t.Helper()
		plan, err := telegramServiceFor(goos, home, telegramServiceUID(), exe, extra)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(plan.File), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(plan.File, plan.Body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, goos := range []string{"darwin", "linux"} {
		telegramServiceGOOS = goos
		if got := telegramPollerRestart(dir); got != "" {
			t.Fatalf("%s with no service file = %q", goos, got)
		}
		if text := telegramPollerOlderText(telegramPollerView{State: pollerOlder}); text != "a poller from a different or unknown build is running; stop the looptender telegram poll in its terminal (Ctrl-C) and start it again" {
			t.Fatalf("%s foreground text = %q", goos, text)
		}
	}
	if runtime.GOOS == "windows" {
		t.Skip("documented in docs/windows.md: a background service for the Telegram poller is not supported on Windows")
	}
	telegramServiceGOOS = "linux"
	write("linux", installed, "--registry", "/example/registry")
	if got := telegramPollerRestart(dir); got != "systemctl --user restart "+telegramServiceUnit {
		t.Fatalf("linux restart = %q", got)
	}
	telegramServiceGOOS = "darwin"
	write("darwin", installed, "--dir", dir, "--registry", "/example/registry")
	kick := "launchctl kickstart -k gui/$(id -u)/" + telegramServiceLabel
	if got := telegramPollerRestart(dir); got != kick {
		t.Fatalf("darwin restart on the installed executable = %q", got)
	}
	if text := telegramPollerOlderText(telegramPollerView{State: pollerOlder, Restart: kick, Version: "main-fedcba987654"}); text != "a poller from a different build from the installed one (main-fedcba987654) is running; restart it on the installed build: "+kick+" (if it runs in a terminal, stop it there first)" {
		t.Fatalf("darwin text = %q", text)
	}
	write("darwin", filepath.Join(t.TempDir(), "old", "looptender"), "--dir", "/example/telegram state", "--registry", "/example/registry")
	if got := telegramPollerRestart(dir); got != "looptender telegram service uninstall && looptender telegram service install --dir '/example/telegram state' --registry /example/registry" {
		t.Fatalf("darwin restart on another executable = %q", got)
	}
}

func TestInstallRetriesBootstrapAndSaysWhenNoPollerIsLeft(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("documented in docs/windows.md: a background service for the Telegram poller is not supported on Windows")
	}
	const tok = "123456789:EXAMPLE_FIRST_USE_TOKEN"
	tgDir := setupPairedTelegramDir(t, tok, time.Now().UTC())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	oldRun, oldGOOS, oldUID, oldSleep := telegramServiceRun, telegramServiceGOOS, telegramServiceUID, telegramServiceSleep
	t.Cleanup(func() {
		telegramServiceRun, telegramServiceGOOS, telegramServiceUID, telegramServiceSleep = oldRun, oldGOOS, oldUID, oldSleep
	})
	telegramServiceUID = func() int { return 501 }
	sleeps := 0
	telegramServiceSleep = func(context.Context, time.Duration) error { sleeps++; return nil }
	for _, tc := range []struct {
		goos      string
		failures  int
		code      int
		bootstrap int
		sleeps    int
		lost      bool
	}{
		{"darwin", 1, exitOK, 2, 1, false},
		{"darwin", 99, exitFailed, telegramBootstrapAttempts, telegramBootstrapAttempts - 1, true},
		{"linux", 99, exitFailed, 0, 0, false},
	} {
		telegramServiceGOOS, sleeps = tc.goos, 0
		home := t.TempDir()
		t.Setenv("HOME", home)
		failures, bootstraps, enables := tc.failures, 0, 0
		telegramServiceRun = func(argv []string) ([]byte, error) {
			switch {
			case argv[0] == "launchctl" && argv[1] == "bootstrap":
				bootstraps++
			case argv[0] == "systemctl" && argv[2] == "enable":
				enables++
			case argv[1] == "print" && strings.HasPrefix(argv[2], "user/"):
				return nil, launchctlExit(113)
			default:
				return nil, nil
			}
			if failures > 0 {
				failures--
				return []byte("Bootstrap failed: 5: Input/output error"), errors.New("exit status 5")
			}
			return nil, nil
		}
		var out, errb bytes.Buffer
		code := telegramCommand(env{ctx: context.Background(), stdout: &out, stderr: &errb}, []string{"service", "install", "--dir", tgDir})
		if code != tc.code || bootstraps != tc.bootstrap || sleeps != tc.sleeps {
			t.Fatalf("%s failing %d: code=%d bootstraps=%d sleeps=%d %s", tc.goos, tc.failures, code, bootstraps, sleeps, &errb)
		}
		if tc.goos == "linux" && enables != 1 {
			t.Fatalf("linux enable ran %d times", enables)
		}
		lost := strings.Contains(errb.String(), "No Telegram poller is running now. Bring it back with: looptender telegram service install --dir "+tgDir)
		if lost != tc.lost {
			t.Fatalf("%s failing %d: stderr = %s", tc.goos, tc.failures, &errb)
		}
		if !tc.lost {
			continue
		}
		line := errb.String()[strings.Index(errb.String(), "Bring it back with: ")+len("Bring it back with: "):]
		failures, bootstraps = 0, 0
		if !runPrintedTelegramCommand(t, line) || bootstraps != 1 {
			t.Fatalf("the printed recovery command %q: bootstraps=%d", line, bootstraps)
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
	if len(r.Checks) != 1 || r.Checks[0].Status != "warning" || !strings.Contains(r.Checks[0].Message, "different build from the installed one (main-fedcba987654)") {
		t.Fatalf("doctor = %+v", r.Checks)
	}
	writePollerBuild(t, dir, telegramPollerBuild{PID: os.Getpid(), Version: "main-0123456789ab", Digest: "installed-digest", StartedAt: time.Now().UTC()})
	r = doctorReport{}
	doctorTelegramPoller(&r, dir)
	if len(r.Checks) != 1 || r.Checks[0].Status != "ok" {
		t.Fatalf("doctor on the installed build = %+v", r.Checks)
	}
	text := awayChannelsText([]awayChannelView{{Name: "Telegram", Poller: pollerOlder, version: "main-fedcba987654"}})
	if !strings.Contains(text, "Telegram (outgoing; a poller from a different build from the installed one (main-fedcba987654) is running") {
		t.Fatalf("channels = %q", text)
	}
}

func runPrintedTelegramCommand(t *testing.T, line string) bool {
	t.Helper()
	for _, part := range strings.Split(strings.TrimSpace(line), " && ") {
		words := strings.Fields(part)
		if len(words) < 4 || words[0] != "looptender" || words[1] != "telegram" || words[2] != "service" {
			t.Fatalf("not a looptender telegram service command: %q", part)
		}
		var out, errb bytes.Buffer
		if code := telegramCommand(env{ctx: context.Background(), stdout: &out, stderr: &errb}, words[2:]); code != exitOK {
			t.Logf("%q: %d %s", part, code, &errb)
			return false
		}
	}
	return true
}

func TestAnInstallWhoseFileCannotBeRemovedPointsToUninstallFirst(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("documented in docs/windows.md: a background service for the Telegram poller is not supported on Windows")
	}
	const tok = "123456789:EXAMPLE_FIRST_USE_TOKEN"
	tgDir := setupPairedTelegramDir(t, tok, time.Now().UTC())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	oldRun, oldGOOS, oldUID, oldSleep, oldRemove := telegramServiceRun, telegramServiceGOOS, telegramServiceUID, telegramServiceSleep, telegramRemoveOwnServiceFile
	t.Cleanup(func() {
		telegramServiceRun, telegramServiceGOOS, telegramServiceUID, telegramServiceSleep, telegramRemoveOwnServiceFile = oldRun, oldGOOS, oldUID, oldSleep, oldRemove
	})
	telegramServiceGOOS, telegramServiceUID = "darwin", func() int { return 501 }
	telegramServiceSleep = func(context.Context, time.Duration) error { return nil }
	telegramRemoveOwnServiceFile = func(string, []byte) bool { return false }
	failing, bootstraps := true, 0
	telegramServiceRun = func(argv []string) ([]byte, error) {
		if argv[0] == "launchctl" && argv[1] == "bootstrap" {
			if failing {
				return []byte("Bootstrap failed: 5: Input/output error"), errors.New("exit status 5")
			}
			bootstraps++
		}
		if argv[1] == "print" && strings.HasPrefix(argv[2], "user/") {
			return nil, launchctlExit(113)
		}
		return nil, nil
	}
	var out, errb bytes.Buffer
	if code := telegramCommand(env{ctx: context.Background(), stdout: &out, stderr: &errb}, []string{"service", "install", "--dir", tgDir}); code != exitFailed {
		t.Fatalf("install = %d", code)
	}
	const marker = "could not be removed. Bring it back with: "
	i := strings.Index(errb.String(), marker)
	if i < 0 {
		t.Fatalf("stderr = %s", &errb)
	}
	line := errb.String()[i+len(marker):]
	if !strings.HasPrefix(line, "looptender telegram service uninstall && looptender telegram service install --dir "+tgDir) {
		t.Fatalf("recovery = %q", line)
	}
	telegramRemoveOwnServiceFile = oldRemove
	failing = false
	if !runPrintedTelegramCommand(t, line) || bootstraps != 1 {
		t.Fatalf("the printed recovery command %q: bootstraps=%d", line, bootstraps)
	}
}

func TestAFailedInstallRemovesOnlyTheFileItWrote(t *testing.T) {
	path := filepath.Join(t.TempDir(), "example.plist")
	if err := os.WriteFile(path, []byte("written by this install"), 0o600); err != nil {
		t.Fatal(err)
	}
	if telegramRemoveOwnServiceFile(path, []byte("something else")) {
		t.Fatal("removed a file another writer changed")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the changed file is gone: %v", err)
	}
	if !telegramRemoveOwnServiceFile(path, []byte("written by this install")) {
		t.Fatal("did not remove its own file")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("own file kept: %v", err)
	}
}
