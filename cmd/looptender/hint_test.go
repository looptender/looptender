package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/testexec"
	"github.com/looptender/looptender/internal/wakehint"
)

type hintTestEnv struct {
	t        *testing.T
	dir      string
	stateDir string
	bbDir    string
	cfgPath  string
	now      time.Time
}

func newHintTestEnv(t *testing.T) *hintTestEnv {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "")
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	bbDir := filepath.Join(dir, "bb")
	if err := os.MkdirAll(bbDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(registryDirEnv, filepath.Join(dir, "registry"))
	t.Setenv(session.DirEnv, filepath.Join(dir, "sessions"))

	bbCLI := filepath.Join(dir, "fake-bb")
	if runtime.GOOS != "windows" {
		script := `#!/bin/sh
d="$FAKE_HINT_BB"
echo "$*" >> "$d/calls"
case "$1 $2" in
"thread show") echo '{"thread":{"status":"idle"}}' ;;
"thread list") echo '[]' ;;
"thread log") echo '[]' ;;
"thread context") echo '{"ok":true}' ;;
"thread interactions") echo '[]' ;;
"thread queue") echo '[]' ;;
"thread tell") echo '{"ok":true}' ;;
"thread stop") echo '{"ok":true}' ;;
"provider-retry explain") echo '{"threadId":"thr_hint_example","diagnostic":null}' ;;
"provider-retry status") echo '{"retries":[]}' ;;
*) echo '{"ok":true}' ;;
esac
`
		testexec.Script(t, bbCLI, script)
		t.Setenv("FAKE_HINT_BB", bbDir)
	}

	cfgPath := filepath.Join(dir, "looptender.yaml")
	cfgBody := fmt.Sprintf(`version: 1
loop:
  name: hint-example
  state_dir: %q
  adapter: bb
  provider: claude-code
  group: claude-account-example
  bb: {thread: thr_hint_example, cli: %q}
  prompt: Continue the fictional loop.
  daemon: {interval: 30s, control_poll: 100ms}
`, stateDir, bbCLI)
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o600); err != nil {
		t.Fatal(err)
	}

	e := &hintTestEnv{
		t:        t,
		dir:      dir,
		stateDir: stateDir,
		bbDir:    bbDir,
		cfgPath:  cfgPath,
		now:      time.Date(2026, 12, 19, 15, 0, 0, 0, time.UTC),
	}
	prevNow := hintNow
	hintNow = func() time.Time { return e.now }
	t.Cleanup(func() { hintNow = prevNow })
	return e
}

func (h *hintTestEnv) run(args ...string) (int, string, string) {
	h.t.Helper()
	var out, errb bytes.Buffer
	code := run(context.Background(), append([]string{"hint"}, args...), &out, &errb)
	return code, out.String(), errb.String()
}

func (h *hintTestEnv) runJSON(args ...string) (int, hintOutput, string) {
	h.t.Helper()
	code, out, errs := h.run(append(args, "--json")...)
	var parsed hintOutput
	if strings.TrimSpace(out) != "" {
		if err := json.Unmarshal([]byte(out), &parsed); err != nil {
			h.t.Fatalf("unmarshal hint json: %v\nstdout: %s\nstderr: %s", err, out, errs)
		}
	}
	return code, parsed, errs
}

func (h *hintTestEnv) bbCalls() string {
	b, _ := os.ReadFile(filepath.Join(h.bbDir, "calls"))
	return string(b)
}

func TestHintPayloadFreeValidation(t *testing.T) {
	h := newHintTestEnv(t)

	cases := []struct {
		name string
		args []string
	}{
		{name: "missing source", args: []string{"-c", h.cfgPath}},
		{name: "invalid source text", args: []string{"-c", h.cfgPath, "--source", "please wake up now"}},
		{name: "invalid event id spaces", args: []string{"-c", h.cfgPath, "--source", "cli", "--event-id", "bad id"}},
		{name: "invalid event id too long", args: []string{"-c", h.cfgPath, "--source", "cli", "--event-id", strings.Repeat("x", 65)}},
		{name: "invalid expires", args: []string{"-c", h.cfgPath, "--source", "cli", "--expires", "tomorrow"}},
		{name: "min interval below floor", args: []string{"-c", h.cfgPath, "--source", "cli", "--min-interval", "500ms"}},
		{name: "positional payload rejected", args: []string{"-c", h.cfgPath, "--source", "cli", "extra-payload"}},
		{name: "unknown flag rejected", args: []string{"-c", h.cfgPath, "--source", "cli", "--message", "hello"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, _ := h.run(tc.args...)
			if code != exitUsage {
				t.Fatalf("code = %d, want %d", code, exitUsage)
			}
		})
	}
}

func TestHintRecordCoalesceDuplicateExpiredAndPermissions(t *testing.T) {
	h := newHintTestEnv(t)

	code, parsed, errs := h.runJSON("-c", h.cfgPath, "--source", "hook", "--event-id", "ev-exp", "--expires", h.now.Add(-time.Second).Format(time.RFC3339))
	if code != exitOK {
		t.Fatalf("expired hint code = %d, stderr = %s", code, errs)
	}
	if parsed.Verdict != wakehint.VerdictExpired || parsed.Recorded || parsed.Checked {
		t.Fatalf("expired output = %+v", parsed)
	}
	if _, err := os.Stat(filepath.Join(h.stateDir, wakehint.FileName)); !os.IsNotExist(err) {
		t.Fatalf("expired hint created %s", wakehint.FileName)
	}

	code, out, errs := h.run("-c", h.cfgPath, "--source", "hook", "--event-id", "ev-1")
	if code != exitOK {
		t.Fatalf("first hint code = %d, stderr = %s", code, errs)
	}
	if !strings.Contains(out, "verdict=run") || !strings.Contains(out, "source=hook") || !strings.Contains(out, "checked=false") {
		t.Fatalf("unexpected text output: %q", out)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(h.stateDir, wakehint.FileName))
		if err != nil {
			t.Fatalf("stat %s: %v", wakehint.FileName, err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Fatalf("wake-hint.json mode = %04o, want 0600", mode)
		}
	}

	h.now = h.now.Add(time.Second)
	code, parsed, errs = h.runJSON("-c", h.cfgPath, "--source", "hook", "--event-id", "ev-1", "--check")
	if code != exitOK {
		t.Fatalf("duplicate code = %d, stderr = %s", code, errs)
	}
	if parsed.Verdict != wakehint.VerdictDuplicate || parsed.Checked || parsed.Recorded || parsed.CoalescedCount != 0 {
		t.Fatalf("duplicate output = %+v", parsed)
	}

	h.now = h.now.Add(time.Second)
	code, parsed, errs = h.runJSON("-c", h.cfgPath, "--source", "bb_plugin", "--event-id", "ev-2", "--check")
	if code != exitOK {
		t.Fatalf("coalesced code = %d, stderr = %s", code, errs)
	}
	if parsed.Verdict != wakehint.VerdictCoalesced || parsed.Checked || !parsed.Pending || parsed.CoalescedCount != 1 {
		t.Fatalf("coalesced output = %+v", parsed)
	}
}

func TestHintCheckRateLimitSkipsSecondCheck(t *testing.T) {
	h := newHintTestEnv(t)
	if _, err := control.Update(h.stateDir, func(f *control.File) {
		f.Enabled = true
		f.Paused = true
	}); err != nil {
		t.Fatal(err)
	}

	code, first, errs := h.runJSON("-c", h.cfgPath, "--source", "scheduler", "--event-id", "tick-1", "--check", "--min-interval", "15s")
	if code != exitOK {
		t.Fatalf("first check code = %d, stderr = %s", code, errs)
	}
	if first.Verdict != wakehint.VerdictRun || !first.Checked || first.Pending {
		t.Fatalf("first check output = %+v", first)
	}
	if len(first.CheckResult) == 0 {
		t.Fatal("expected checkResult JSON on first check")
	}
	var tickRes map[string]any
	if err := json.Unmarshal(first.CheckResult, &tickRes); err != nil {
		t.Fatalf("unmarshal checkResult: %v", err)
	}
	if tickRes["action"] != "none" {
		t.Fatalf("paused loop check action = %v, want none", tickRes["action"])
	}
	if h.bbCalls() != "" {
		t.Fatalf("paused loop should not call bb, got %q", h.bbCalls())
	}

	h.now = h.now.Add(5 * time.Second)
	code, second, errs := h.runJSON("-c", h.cfgPath, "--source", "scheduler", "--event-id", "tick-2", "--check", "--min-interval", "15s")
	if code != exitOK {
		t.Fatalf("rate-limited check code = %d, stderr = %s", code, errs)
	}
	if second.Verdict != wakehint.VerdictRateLimited || second.Checked || second.RetryAfter == "" {
		t.Fatalf("rate-limited output = %+v", second)
	}
	if len(second.CheckResult) != 0 {
		t.Fatalf("rate-limited hint should not run check, got %s", string(second.CheckResult))
	}
}

func TestHintCheckHonorsStopHold(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses unix shell stand-in for bb")
	}
	h := newHintTestEnv(t)
	if _, err := control.Update(h.stateDir, func(f *control.File) {
		f.Enabled = true
		f.Stop = true
	}); err != nil {
		t.Fatal(err)
	}

	code, res, errs := h.runJSON("-c", h.cfgPath, "--source", "headless_exit", "--event-id", "stop-1", "--check")
	if code != exitOK {
		t.Fatalf("stop hold check code = %d, stderr = %s", code, errs)
	}
	if res.Verdict != wakehint.VerdictRun || !res.Checked {
		t.Fatalf("stop hold output = %+v", res)
	}
	if strings.Contains(h.bbCalls(), "thread tell") {
		t.Fatalf("stop hold must never wake thread, calls = %q", h.bbCalls())
	}
	ctrl, err := control.Load(h.stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if !ctrl.Stop {
		t.Fatal("hint --check must preserve stop control")
	}
}

func TestHintCorruptFileFailsClosed(t *testing.T) {
	h := newHintTestEnv(t)
	if err := os.MkdirAll(h.stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.stateDir, wakehint.FileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errs := h.run("-c", h.cfgPath, "--source", "cli", "--check")
	if code != exitFailed {
		t.Fatalf("corrupt wake-hint.json code = %d, want %d (stderr: %s)", code, exitFailed, errs)
	}
	if h.bbCalls() != "" {
		t.Fatalf("corrupt wake-hint.json must not run check, calls = %q", h.bbCalls())
	}
}

func TestHintStatsMissingFileIsReadOnly(t *testing.T) {
	h := newHintTestEnv(t)

	code, out, errs := h.run("-c", h.cfgPath, "--stats")
	if code != exitOK {
		t.Fatalf("stats text code = %d, stderr = %s", code, errs)
	}
	if !strings.Contains(out, "present=false") || !strings.Contains(out, "loop=hint-example") {
		t.Fatalf("unexpected stats text output: %q", out)
	}

	code, jsonOut, errs := h.run("-c", h.cfgPath, "--stats", "--json")
	if code != exitOK {
		t.Fatalf("stats json code = %d, stderr = %s", code, errs)
	}
	var parsed hintStatsOutput
	if err := json.Unmarshal([]byte(jsonOut), &parsed); err != nil {
		t.Fatalf("unmarshal stats json: %v\nstdout: %s", err, jsonOut)
	}
	if parsed.Present || parsed.Loop != "hint-example" || parsed.Summary.TotalTriggered != 0 {
		t.Fatalf("unexpected missing stats output: %+v", parsed)
	}
	if _, err := os.Lstat(h.stateDir); !os.IsNotExist(err) {
		t.Fatalf("--stats created stateDir when wake-hint.json was missing")
	}
}

func TestHintStatsRejectsInvalidCombinationsAndArgs(t *testing.T) {
	h := newHintTestEnv(t)

	cases := []struct {
		name string
		args []string
	}{
		{name: "stats with positional arg", args: []string{"-c", h.cfgPath, "--stats", "extra"}},
		{name: "stats with unknown flag", args: []string{"-c", h.cfgPath, "--stats", "--bogus"}},
		{name: "stats with source", args: []string{"-c", h.cfgPath, "--stats", "--source", "cli"}},
		{name: "stats with event-id", args: []string{"-c", h.cfgPath, "--stats", "--event-id", "ev-1"}},
		{name: "stats with check", args: []string{"-c", h.cfgPath, "--stats", "--check"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, _ := h.run(tc.args...)
			if code != exitUsage {
				t.Fatalf("code = %d, want %d", code, exitUsage)
			}
		})
	}
}

func TestHintStatsReportsCountsAndDelays(t *testing.T) {
	h := newHintTestEnv(t)
	pol := wakehint.Policy{MinInterval: 15 * time.Second, MaxPerHour: 60}

	if _, err := wakehint.Record(h.stateDir, wakehint.Hint{
		Source:     wakehint.SourceHeadlessExit,
		EventID:    "stats-evt-1",
		ReceivedAt: h.now,
	}, pol, h.now); err != nil {
		t.Fatal(err)
	}
	if _, err := wakehint.Record(h.stateDir, wakehint.Hint{
		Source:     wakehint.SourceHeadlessExit,
		EventID:    "stats-evt-1",
		ReceivedAt: h.now.Add(100 * time.Millisecond),
	}, pol, h.now.Add(100*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := wakehint.ConsumePending(h.stateDir, pol, h.now.Add(250*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, err := wakehint.Record(h.stateDir, wakehint.Hint{
		Source:     wakehint.SourceHook,
		EventID:    "stats-evt-2",
		ReceivedAt: h.now.Add(5 * time.Second),
	}, pol, h.now.Add(5*time.Second)); err != nil {
		t.Fatal(err)
	}

	code, textOut, errs := h.run("-c", h.cfgPath, "--stats")
	if code != exitOK {
		t.Fatalf("stats text code = %d, stderr = %s", code, errs)
	}
	for _, want := range []string{
		"present=true",
		"recorded=2",
		"triggered=1",
		"duplicated=1",
		"rate_limited=1",
		"samples=1",
		"delay_ms=250/250/250",
		"source=headless_exit",
		"source=hook",
	} {
		if !strings.Contains(textOut, want) {
			t.Fatalf("stats text missing %q:\n%s", want, textOut)
		}
	}

	code, jsonOut, errs := h.run("-c", h.cfgPath, "--stats", "--json")
	if code != exitOK {
		t.Fatalf("stats json code = %d, stderr = %s", code, errs)
	}
	var parsed hintStatsOutput
	if err := json.Unmarshal([]byte(jsonOut), &parsed); err != nil {
		t.Fatalf("unmarshal stats json: %v\nstdout: %s", err, jsonOut)
	}
	if !parsed.Present || !parsed.Pending || parsed.Summary.TotalTriggered != 1 || parsed.Summary.TotalDuplicated != 1 || parsed.Summary.TotalRateLimited != 1 {
		t.Fatalf("unexpected stats json: %+v", parsed)
	}
	if len(parsed.RecentDelays) != 1 || parsed.RecentDelays[0].DelayMs != 250 || parsed.RecentDelays[0].Source != wakehint.SourceHeadlessExit {
		t.Fatalf("unexpected recentDelays: %+v", parsed.RecentDelays)
	}
	if strings.Contains(jsonOut, "stats-evt-1") || strings.Contains(jsonOut, "stats-evt-2") {
		t.Fatalf("stats json leaked raw event id: %s", jsonOut)
	}
}

func TestHintStatsCorruptFileFailsClosed(t *testing.T) {
	h := newHintTestEnv(t)
	if err := os.MkdirAll(h.stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.stateDir, wakehint.FileName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, _ := h.run("-c", h.cfgPath, "--stats")
	if code != exitFailed {
		t.Fatalf("corrupt --stats code = %d, want %d", code, exitFailed)
	}
}
