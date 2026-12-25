package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
)

type launchctlExit int

func (c launchctlExit) Error() string { return fmt.Sprintf("exit status %d", int(c)) }
func (c launchctlExit) ExitCode() int { return int(c) }

type standInLaunchd struct {
	loaded     map[string]bool
	noLogin    bool
	stuck      bool
	bootstraps int
	twoCopies  bool
}

func (l *standInLaunchd) run(args ...string) int {
	target := args[1]
	label := target[strings.LastIndex(target, "/")+1:]
	isDomain := strings.Count(target, "/") == 1
	if l.noLogin && strings.HasPrefix(target, "gui/") {
		return launchdNoSuchDomain
	}
	switch args[0] {
	case "print":
		if isDomain || l.loaded[target] {
			return 0
		}
		return launchdNoSuchService
	case "bootout":
		if !l.loaded[target] {
			return 3
		}
		if !l.stuck {
			delete(l.loaded, target)
		}
		return 0
	case "bootstrap":
		body, err := os.ReadFile(args[2])
		if err != nil || launchdBackgroundOnly(body) != strings.HasPrefix(target, "user/") {
			return 5
		}
		label = strings.TrimSuffix(filepath.Base(args[2]), ".plist")
		for _, d := range []string{"gui/501/", "user/501/"} {
			l.twoCopies = l.twoCopies || l.loaded[d+label]
		}
		l.loaded[target+"/"+label] = true
		l.bootstraps++
		return 0
	}
	return 1
}

func (l *standInLaunchd) restart(t *testing.T, agents string) {
	t.Helper()
	l.loaded = map[string]bool{}
	files, err := filepath.Glob(filepath.Join(agents, "*.plist"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		body, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if !launchdBackgroundOnly(body) {
			l.loaded["gui/501/"+strings.TrimSuffix(filepath.Base(f), ".plist")] = true
		}
	}
}

func asEarlierInstall(t *testing.T, path string) {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	old := strings.Replace(string(body), "<key>RunAtLoad</key>", "<key>LimitLoadToSessionType</key><string>Background</string>\n<key>RunAtLoad</key>", 1)
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLaunchdServiceState(t *testing.T) {
	for _, tc := range []struct {
		login, background int
		want              string
	}{
		{0, 113, serviceLoaded},
		{113, 0, serviceLoadedUntilRestart},
		{112, 0, serviceLoadedUntilRestart},
		{113, 113, serviceAbsent},
		{112, 113, serviceAbsent},
		{1, 113, serviceUnknown},
		{113, 1, serviceUnknown},
	} {
		got := launchdServiceState(func(target string) (int, error) {
			if strings.HasPrefix(target, "gui/") {
				return tc.login, nil
			}
			return tc.background, nil
		}, 501, "dev.example.service")
		if got != tc.want {
			t.Errorf("login %d background %d = %q, want %q", tc.login, tc.background, got, tc.want)
		}
	}
}

func TestTelegramServiceComesBackAfterARestart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("documented in docs/windows.md: a background service for the Telegram poller is not supported on Windows")
	}
	tgDir := setupPairedTelegramDir(t, "123456789:EXAMPLE_FIRST_USE_TOKEN", time.Now().UTC())
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	oldRun, oldGOOS, oldUID, oldSleep := telegramServiceRun, telegramServiceGOOS, telegramServiceUID, telegramServiceSleep
	t.Cleanup(func() {
		telegramServiceRun, telegramServiceGOOS, telegramServiceUID, telegramServiceSleep = oldRun, oldGOOS, oldUID, oldSleep
	})
	l := &standInLaunchd{loaded: map[string]bool{}}
	telegramServiceGOOS, telegramServiceUID = "darwin", func() int { return 501 }
	telegramServiceSleep = func(context.Context, time.Duration) error { return nil }
	telegramServiceRun = func(argv []string) ([]byte, error) {
		if code := l.run(argv[1:]...); code != 0 {
			return nil, launchctlExit(code)
		}
		return nil, nil
	}
	run := func(args ...string) (int, string) {
		var out, errb bytes.Buffer
		code := telegramCommand(env{ctx: context.Background(), stdout: &out, stderr: &errb}, args)
		return code, out.String() + errb.String()
	}
	install := func() (int, string) { return run("service", "install", "--dir", tgDir) }
	doctor := func() string {
		var r doctorReport
		doctorTelegramPoller(&r, tgDir)
		return fmt.Sprintf("%+v", r.Checks)
	}
	agents := filepath.Join(home, "Library", "LaunchAgents")
	file := filepath.Join(agents, telegramServiceLabel+".plist")
	login, background := "gui/501/"+telegramServiceLabel, "user/501/"+telegramServiceLabel
	command := "looptender telegram service install --dir " + tgDir

	if code, out := install(); code != exitOK || !l.loaded[login] {
		t.Fatalf("install: %d %s", code, out)
	}
	l.restart(t, agents)
	if _, out := run("service", "status", "--dir", tgDir); !l.loaded[login] || !strings.Contains(out, "Service: installed and loaded (") {
		t.Fatalf("after a restart: %v %s", l.loaded, out)
	}

	asEarlierInstall(t, file)
	l.loaded = map[string]bool{background: true}
	if _, out := run("service", "status", "--dir", tgDir); !strings.Contains(out, "not expected to load again after a restart") || !strings.Contains(out, command) {
		t.Fatalf("earlier install, loaded: %s", out)
	}
	if out := doctor(); !strings.Contains(out, "telegram.service") || !strings.Contains(out, command) {
		t.Fatalf("doctor, earlier install, loaded: %s", out)
	}
	l.restart(t, agents)
	for name, out := range map[string]string{
		"service status": func() string { _, o := run("service", "status", "--dir", tgDir); return o }(),
		"status":         func() string { _, o := run("status", "--dir", tgDir); return o }(),
		"doctor":         doctor(),
	} {
		if !strings.Contains(out, "installed but not loaded, for example after a restart") || !strings.Contains(out, command) {
			t.Fatalf("%s after a restart of an earlier install: %s", name, out)
		}
	}

	if !runPrintedTelegramCommand(t, command) || !l.loaded[login] || l.loaded[background] || l.twoCopies {
		t.Fatalf("the printed command after a restart of an earlier install: %v two=%v", l.loaded, l.twoCopies)
	}
	if body, _ := os.ReadFile(file); launchdBackgroundOnly(body) {
		t.Fatalf("old property list kept: %s", body)
	}
	if code, out := run("service", "install", "--dir", tgDir, "--registry", "/example/registry"); code != exitFailed || !l.loaded[login] || !strings.Contains(out, "To keep them: "+command) {
		t.Fatalf("install with other settings: %d %s", code, out)
	}
	asEarlierInstall(t, file)

	l.loaded = map[string]bool{background: true}
	l.stuck = true
	before, _ := os.ReadFile(file)
	n := l.bootstraps
	if code, out := install(); code != exitFailed || l.bootstraps != n || !strings.Contains(out, "must not start beside it") {
		t.Fatalf("install beside a copy that stays loaded: %d %s", code, out)
	}
	if after, _ := os.ReadFile(file); !bytes.Equal(before, after) {
		t.Fatal("a refused install changed the property list")
	}
	l.stuck, l.noLogin = false, true
	if code, out := install(); code != exitFailed || !l.loaded[background] || !strings.Contains(out, "not logged in at the Mac's own screen") {
		t.Fatalf("install without a login session: %d %s", code, out)
	}
	l.noLogin = false
	if code, out := install(); code != exitOK || !l.loaded[login] || l.loaded[background] || l.twoCopies {
		t.Fatalf("install over an earlier one: %d %s %v two=%v", code, out, l.loaded, l.twoCopies)
	}
	if body, _ := os.ReadFile(file); launchdBackgroundOnly(body) {
		t.Fatalf("old property list kept: %s", body)
	}

	if err := os.WriteFile(file, []byte("a property list someone else wrote"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := install(); code != exitFailed || !l.loaded[login] || !strings.Contains(out, "refused, nothing changed") {
		t.Fatalf("install over a file it did not write: %d %s", code, out)
	}
	if body, _ := os.ReadFile(file); string(body) != "a property list someone else wrote" {
		t.Fatalf("a file it did not write was replaced: %s", body)
	}

	l.loaded[background] = true
	if code, out := run("service", "uninstall", "--dir", tgDir); code != exitOK || len(l.loaded) != 0 {
		t.Fatalf("uninstall: %d %s %v", code, out, l.loaded)
	}
}

func TestTelegramSystemdInstallReplacesItsOwnUnit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("documented in docs/windows.md: a background service for the Telegram poller is not supported on Windows")
	}
	root := t.TempDir()
	tgDir := filepath.Join(root, `100% "example" state`)
	if err := os.Rename(setupPairedTelegramDir(t, "123456789:EXAMPLE_FIRST_USE_TOKEN", time.Now().UTC()), tgDir); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	oldRun, oldGOOS := telegramServiceRun, telegramServiceGOOS
	t.Cleanup(func() { telegramServiceRun, telegramServiceGOOS = oldRun, oldGOOS })
	telegramServiceGOOS = "linux"
	var ran []string
	telegramServiceRun = func(argv []string) ([]byte, error) { ran = append(ran, strings.Join(argv, " ")); return nil, nil }
	install := func(args ...string) (int, string) {
		var out, errb bytes.Buffer
		code := telegramCommand(env{ctx: context.Background(), stdout: &out, stderr: &errb}, append([]string{"service", "install"}, args...))
		return code, out.String() + errb.String()
	}
	for i := 0; i < 2; i++ {
		ran = nil
		if code, out := install("--dir", tgDir); code != exitOK {
			t.Fatalf("install %d: %d %s", i, code, out)
		}
	}
	if len(ran) != 3 || ran[2] != "systemctl --user restart "+telegramServiceUnit {
		t.Fatalf("replacing the unit ran %q", ran)
	}
	if got, want := telegramInstallCommand(), "looptender telegram service install --dir "+shellQuote(tgDir); got != want {
		t.Fatalf("command = %q, want %q", got, want)
	}
	unit := filepath.Join(home, ".config", "systemd", "user", telegramServiceUnit)
	if err := os.WriteFile(unit, []byte("[Service]\nExecStart=/example/other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ran = nil
	if code, out := install("--dir", tgDir); code != exitFailed || len(ran) != 0 || !strings.Contains(out, "not a Telegram poller service file") {
		t.Fatalf("install over another unit: %d %s %q", code, out, ran)
	}
}
