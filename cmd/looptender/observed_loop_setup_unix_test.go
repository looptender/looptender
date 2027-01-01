//go:build unix

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func observedSetup(t *testing.T, extra ...string) (int, string, string, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "setup")
	var out, errOut bytes.Buffer
	e := env{ctx: context.Background(), stdout: &out, stderr: &errOut}
	args := append([]string{"--non-interactive", "--agent", "sessionpipe", "--name", "observed-example", "--session", spSession, "--directory", dir}, extra...)
	return setupLoop(e, args, strings.NewReader(""), noCLI), out.String(), errOut.String(), dir
}

func TestObservedSetupKeepsTheIntervalItIsGiven(t *testing.T) {
	for _, tc := range []struct {
		name  string
		extra []string
		want  time.Duration
		key   bool
	}{
		{"given", []string{"--interval", "30s"}, 30 * time.Second, true},
		{"not given", nil, config.DefaultDaemonInterval, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out, errOut, dir := observedSetup(t, tc.extra...)
			if code != exitOK {
				t.Fatalf("exit %d: %s", code, errOut)
			}
			path := filepath.Join(dir, config.FileName)
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Loop.Daemon.Interval.Duration; got != tc.want {
				t.Errorf("the loop checks every %s, want %s", got, tc.want)
			}
			written, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(string(written), "daemon:"); got != tc.key {
				t.Errorf("daemon key written=%t, want %t:\n%s", got, tc.key, written)
			}
			if line := "Checks: every " + tc.want.String(); !strings.Contains(out, line) {
				t.Errorf("the summary lacks %q:\n%s", line, out)
			}
		})
	}
}

func TestObservedSetupRefusesWhatItWouldDrop(t *testing.T) {
	for _, tc := range []struct {
		flag, value, message string
	}{
		{"interval", "5s", "--interval must be at least 10s"},
		{"wake-every", "10m", "--wake-every does not apply to --agent sessionpipe"},
		{"stall-after", "10m", "--stall-after does not apply to --agent sessionpipe"},
		{"backoff", "10m", "--backoff does not apply to --agent sessionpipe"},
		{"max-nudges", "2", "--max-nudges does not apply to --agent sessionpipe"},
		{"max-reprompts", "2", "--max-reprompts does not apply to --agent sessionpipe"},
		{"max-sends", "2", "--max-sends does not apply to --agent sessionpipe"},
	} {
		t.Run(tc.flag, func(t *testing.T) {
			code, out, errOut, dir := observedSetup(t, "--"+tc.flag, tc.value)
			if code != exitUsage || !strings.Contains(errOut, tc.message) {
				t.Fatalf("exit %d: %s %s", code, out, errOut)
			}
			if _, err := os.Stat(dir); err == nil {
				t.Fatal("a refused setup created its directory")
			}
		})
	}
}

func observedLoop(t *testing.T, send string) *config.Config {
	t.Helper()
	text := "version: 1\nloop:\n  name: observed-example\n  state_dir: " + t.TempDir() + "\n  adapter: sessionpipe\n  sessionpipe:\n    session: " + spSession +
		"\n    events_file: " + filepath.Join(t.TempDir(), "events.jsonl") + "\n"
	if send != "" {
		text += "    send: " + send + "\n  prompt: Continue the fictional example task.\n"
	}
	cfg, err := config.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestDoctorAsksNoConnectivityCheckForALoopThatSendsNothing(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "probed")
	t.Setenv("LOOPTENDER_NET_PROBE", "touch "+marker+"; exit 1")
	for _, tc := range []struct {
		name, send, status, text string
		probed                   bool
	}{
		{"observed only", "", "ok", "only observes its session and sends it nothing", false},
		{"observed and woken", config.SessionpipeSendWakeOnly, "warning", "could not reach", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			os.Remove(marker)
			cfg := observedLoop(t, tc.send)
			var r doctorReport
			doctorNetworkCheck(context.Background(), &r, cfg.Loop, state.File{}, false, "example.yaml")
			if len(r.Checks) != 1 || r.Checks[0].ID != "network.check" || r.Checks[0].Status != tc.status || !strings.Contains(r.Checks[0].Message, tc.text) {
				t.Fatalf("%+v", r.Checks)
			}
			if _, err := os.Stat(marker); (err == nil) != tc.probed {
				t.Fatalf("the connectivity check ran=%t, want %t", err == nil, tc.probed)
			}
		})
	}
}

func TestAnObservedLoopIsNotWarnedAboutASingleRoute(t *testing.T) {
	for _, send := range []string{"", config.SessionpipeSendWakeOnly} {
		if w := singleRouteWarning(observedLoop(t, send)); w != "" {
			t.Errorf("send %q: an observed loop, which cannot have another route, was warned: %s", send, w)
		}
	}
	text := "version: 1\nloop:\n  name: example-loop\n  state_dir: " + t.TempDir() + "\n  adapter: claude\n  prompt: Continue the fictional example task.\n  claude:\n    workdir: " + t.TempDir() + "\n"
	cfg, err := config.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if w := singleRouteWarning(cfg); !strings.Contains(w, "single route") {
		t.Errorf("a headless loop with no other route was not warned: %q", w)
	}
}
