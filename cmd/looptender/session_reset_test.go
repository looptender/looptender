package main

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/looptender/looptender/internal/control"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/lock"
)

const resetSessionID = "sess_example_0001"

func sessionResetFixture(t *testing.T, edit func(string) string) (path, target string) {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "")
	dir := t.TempDir()
	text := `version: 1
loop:
  name: example-loop
  state_dir: state
  prompt: Continue the fictional loop.
  fallbacks: fallbacks.yaml
  adapter: custom
  custom:
    name: example-agent
    workdir: .
    definition:
      start: [absent-example-agent, run, --json]
      resume: [absent-example-agent, run, --json, --session, "{session}"]
      output: {format: json}
      session: {field: session}
      finished: {field: status, equals: [ok]}
      capabilities: {exact_resume: true, can_be_stopped: true}
`
	if edit != nil {
		text = edit(text)
	}
	writeCustom(t, filepath.Join(dir, "looptender.yaml"), text, 0o600)
	writeCustom(t, filepath.Join(dir, "fallbacks.yaml"), `version: 1
candidates:
  - id: bb-fallback
    adapter: bb
    provider: example-provider
    bb: {thread: thr_example123, cli: absent-bb}
    probe: {kind: command, command: [absent-probe]}
`, 0o600)
	path = filepath.Join(dir, "looptender.yaml")
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"enable", "-c", path}, &out, &errOut); code != exitOK {
		t.Fatalf("enable: %d %s", code, errOut.String())
	}
	target = filepath.Join(dir, "state", "targets", "primary")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"run.json": `{"pid":1,"stopKey":"example-key","startedAt":"2026-01-01T00:00:00Z","argv0":"absent-example-agent"}`,
		"exit":     "0\n",
		"stdout":   `{"status":"ok","session":"` + resetSessionID + `"}`,
		"session":  resetSessionID + "\n",
	} {
		writeCustom(t, filepath.Join(target, name), content, 0o600)
	}
	return path, target
}

func runKeepgoing(args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := run(context.Background(), args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestSessionResetCommand(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	path, target := sessionResetFixture(t, nil)
	if code, _, errs := runKeepgoing("await-user", "-c", path, "--note", "fictional question"); code != exitOK {
		t.Fatal(errs)
	}
	code, out, errs := runKeepgoing("session", "reset", "-c", path)
	if code != exitOK || !strings.Contains(out, "example-loop: session reset; the next turn on primary starts a new conversation") || !strings.Contains(out, "run looptender resume when you are ready") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	if _, err := os.Stat(filepath.Join(target, "session")); !os.IsNotExist(err) {
		t.Fatalf("the session is still saved: %v", err)
	}
	_, status, _ := runKeepgoing("status", "-c", path, "--json")
	if !strings.Contains(status, `"awaitingUser": true`) {
		t.Fatalf("the hold was cleared: %s", status)
	}
	runKeepgoing("resume", "-c", path)
	runKeepgoing("tick", "-c", path, "--dry-run")
	if _, err := os.Stat(filepath.Join(target, "session")); !os.IsNotExist(err) {
		t.Fatalf("a check restored the reset session: %v", err)
	}
	events, _ := os.ReadFile(filepath.Join(filepath.Dir(path), "state", "runs.jsonl"))
	if !strings.Contains(string(events), `"event":"session_reset"`) || !strings.Contains(string(events), `"by":"terminal"`) || !strings.Contains(string(events), `"hadSession":true`) {
		t.Fatalf("event log: %s", events)
	}
	_, timeline, _ := runKeepgoing("timeline", "-c", path)
	if !strings.Contains(timeline, "session reset from a terminal or scheduler (no BB thread identity)") || strings.Contains(timeline, resetSessionID) {
		t.Fatalf("timeline: %s", timeline)
	}

	t.Setenv("BB_THREAD_ID", "thr_example_owner")
	code, out, errs = runKeepgoing("session", "reset", "-c", path, "--json", "--note", "fictional reason")
	var report sessionResetReport
	if code != exitOK || json.Unmarshal([]byte(out), &report) != nil || report.Type != "session_reset" || report.Target != "primary" || report.HadSession || report.By != "thread" || len(report.Holds) != 0 {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	events, _ = os.ReadFile(filepath.Join(filepath.Dir(path), "state", "runs.jsonl"))
	if !strings.Contains(string(events), `"thread":"thr_example_owner"`) || !strings.Contains(string(events), "fictional reason") {
		t.Fatalf("event log: %s", events)
	}
	if _, timeline, _ := runKeepgoing("timeline", "-c", path); !strings.Contains(timeline, "session reset by a BB thread") || strings.Contains(timeline, "thr_example_owner") {
		t.Fatalf("timeline: %s", timeline)
	}
}

func TestSessionResetRefusals(t *testing.T) {
	saved := func(t *testing.T, target string) {
		t.Helper()
		if b, err := os.ReadFile(filepath.Join(target, "session")); err != nil || strings.TrimSpace(string(b)) != resetSessionID {
			t.Fatalf("the saved session changed: %q %v", b, err)
		}
		if _, err := os.Stat(filepath.Join(target, "session-reset")); !os.IsNotExist(err) {
			t.Fatalf("a reset was recorded: %v", err)
		}
	}
	t.Run("a turn is running", func(t *testing.T) {
		t.Setenv("BB_THREAD_ID", "")
		path, target := sessionResetFixture(t, nil)
		writeCustom(t, filepath.Join(target, "run.json"), `{"pid":1,"stopKey":"example-key","liveness":"lock","startedAt":"2026-01-01T00:00:00Z","argv0":"absent-example-agent"}`, 0o600)
		held, err := lock.AcquireNamed(target, "turn")
		if err != nil {
			t.Fatal(err)
		}
		defer held.Release()
		code, _, errs := runKeepgoing("session", "reset", "-c", path)
		if code != exitFailed || !strings.Contains(errs, "a turn is running on primary") {
			t.Fatalf("%d %s", code, errs)
		}
		saved(t, target)
	})
	t.Run("a check is running", func(t *testing.T) {
		t.Setenv("BB_THREAD_ID", "")
		path, target := sessionResetFixture(t, nil)
		held, err := lock.Acquire(filepath.Join(filepath.Dir(path), "state"))
		if err != nil {
			t.Fatal(err)
		}
		defer held.Release()
		if code, _, errs := runKeepgoing("session", "reset", "-c", path); code != exitSkipped || !strings.Contains(errs, "a check is running") {
			t.Fatalf("%d %s", code, errs)
		}
		saved(t, target)
	})
	t.Run("not the owner", func(t *testing.T) {
		path, target := sessionResetFixture(t, nil)
		t.Setenv("BB_THREAD_ID", "thr_example_owner")
		if code, _, errs := runKeepgoing("enable", "-c", path); code != exitOK {
			t.Fatal(errs)
		}
		t.Setenv("BB_THREAD_ID", "thr_example_other")
		if code, _, errs := runKeepgoing("session", "reset", "-c", path); code != exitFailed || !strings.Contains(errs, "ownership:") {
			t.Fatalf("%d %s", code, errs)
		}
		saved(t, target)
		t.Setenv("BB_THREAD_ID", "thr_example_owner")
		if code, _, errs := runKeepgoing("session", "reset", "-c", path); code != exitOK {
			t.Fatalf("the owner was refused: %d %s", code, errs)
		}
	})
	t.Run("the loop's own supervised session", func(t *testing.T) {
		path, target := sessionResetFixture(t, nil)
		stateDir := filepath.Join(filepath.Dir(path), "state")
		t.Setenv(control.SupervisedLoopVar, stateDir)
		if code, _, errs := runKeepgoing("session", "reset", "-c", path); code != exitUsage || !strings.Contains(errs, "session reset is a person's step") {
			t.Fatalf("%d %s", code, errs)
		}
		saved(t, target)
		if events, _ := os.ReadFile(filepath.Join(stateDir, "runs.jsonl")); strings.Contains(string(events), `"event":"session_reset"`) {
			t.Fatalf("a refused reset was recorded: %s", events)
		}
		t.Setenv(control.SupervisedLoopVar, filepath.Join(t.TempDir(), "another-loop"))
		if code, _, errs := runKeepgoing("session", "reset", "-c", path); code != exitOK {
			t.Fatalf("a session supervised by another loop was refused: %d %s", code, errs)
		}
	})
	t.Run("the BB thread the loop is supervising", func(t *testing.T) {
		path, _ := sessionResetFixture(t, nil)
		dir := filepath.Dir(path)
		bbLoop := filepath.Join(dir, "bb-loop.yaml")
		writeCustom(t, bbLoop, `version: 1
loop:
  name: example-bb-loop
  state_dir: bb-state
  prompt: Continue the fictional loop.
  fallbacks: bb-fallbacks.yaml
  adapter: bb
  bb: {thread: thr_example_owner, cli: absent-bb}
`, 0o600)
		writeCustom(t, filepath.Join(dir, "bb-fallbacks.yaml"), `version: 1
candidates:
  - id: codex-route
    adapter: codex
    provider: codex
    codex: {cli: absent-codex, workdir: .}
    probe: {kind: command, command: [absent-probe]}
`, 0o600)
		t.Setenv("BB_THREAD_ID", "thr_example_owner")
		if code, _, errs := runKeepgoing("enable", "-c", bbLoop); code != exitOK {
			t.Fatal(errs)
		}
		if code, _, errs := runKeepgoing("session", "reset", "-c", bbLoop, "--target", "codex-route"); code != exitUsage || !strings.Contains(errs, "session reset is a person's step") {
			t.Fatalf("%d %s", code, errs)
		}
		if _, err := os.Stat(filepath.Join(dir, "bb-state", "targets", "codex-route", "session-reset")); !os.IsNotExist(err) {
			t.Fatalf("a reset was recorded: %v", err)
		}
		t.Setenv("BB_THREAD_ID", "")
		if code, _, errs := runKeepgoing("session", "reset", "-c", bbLoop, "--target", "codex-route"); code != exitOK {
			t.Fatalf("a terminal was refused: %d %s", code, errs)
		}
	})
	for name, tc := range map[string]struct {
		args []string
		edit func(string) string
		want string
	}{
		"a BB target":            {[]string{"--target", "bb-fallback"}, nil, "target bb-fallback is bb, whose conversation looptender does not own"},
		"an unknown target":      {[]string{"--target", "nobody"}, nil, `no target "nobody"`},
		"an extra argument":      {[]string{"primary"}, nil, "usage: looptender session reset"},
		"dry run is unsupported": {[]string{"--dry-run"}, nil, "does not support --dry-run"},
		"an agent with no resume": {nil, func(s string) string {
			s = strings.Replace(s, "      resume: [absent-example-agent, run, --json, --session, \"{session}\"]\n", "", 1)
			s = strings.Replace(s, "      session: {field: session}\n", "", 1)
			return strings.Replace(s, "exact_resume: true, ", "", 1)
		}, "every turn already starts a new conversation"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("BB_THREAD_ID", "")
			path, target := sessionResetFixture(t, tc.edit)
			code, _, errs := runKeepgoing(append([]string{"session", "reset", "-c", path}, tc.args...)...)
			if code != exitUsage || !strings.Contains(errs, tc.want) {
				t.Fatalf("%d %s", code, errs)
			}
			saved(t, target)
		})
	}
	path, _ := sessionResetFixture(t, nil)
	if code, _, errs := runKeepgoing("status", "-c", path, "--target", "primary"); code != exitUsage || !strings.Contains(errs, "--target is only supported by session reset") {
		t.Fatalf("%d %s", code, errs)
	}
	if code, _, errs := runKeepgoing("session"); code != exitUsage || !strings.Contains(errs, "session needs a subcommand") {
		t.Fatalf("%d %s", code, errs)
	}
	if code, _, errs := runKeepgoing("session", "forget", "-c", path); code != exitUsage || !strings.Contains(errs, `unknown command "session forget"`) {
		t.Fatalf("%d %s", code, errs)
	}
}

func TestSessionResetUnavailableRecords(t *testing.T) {
	for _, name := range []string{"control.json", "state.json", "targets/primary/run.json"} {
		t.Run(name, func(t *testing.T) {
			path, target := sessionResetFixture(t, nil)
			writeCustom(t, filepath.Join(filepath.Dir(path), "state", name), "{broken", 0o600)
			code, _, _ := runKeepgoing("session", "reset", "-c", path)
			if code == exitOK {
				t.Fatal("reset accepted unavailable record")
			}
			b, err := os.ReadFile(filepath.Join(target, "session"))
			if err != nil || strings.TrimSpace(string(b)) != resetSessionID {
				t.Fatalf("session changed: %q %v", b, err)
			}
		})
	}
}

func TestSessionResetPreservesAllHolds(t *testing.T) {
	path, _ := sessionResetFixture(t, nil)
	ctlPath := filepath.Join(filepath.Dir(path), "state", "control.json")
	before := []byte(`{"enabled":false,"paused":true,"stop":true,"awaitingUser":true,"completed":true}`)
	writeCustom(t, ctlPath, string(before), 0o600)
	code, out, errs := runKeepgoing("session", "reset", "-c", path, "--json")
	var report sessionResetReport
	if code != exitOK || json.Unmarshal([]byte(out), &report) != nil || len(report.Holds) != 5 {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	after, err := os.ReadFile(ctlPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("controls changed: %s %v", after, err)
	}
}

func TestSessionResetReportsPartialDiagnosticFailure(t *testing.T) {
	for _, name := range []string{"runs.jsonl", "incidents.json"} {
		t.Run(name, func(t *testing.T) {
			path, target := sessionResetFixture(t, nil)
			file := filepath.Join(filepath.Dir(path), "state", name)
			if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if err := os.Mkdir(file, 0700); err != nil {
				t.Fatal(err)
			}
			code, _, errs := runKeepgoing("session", "reset", "-c", path)
			if code != exitFailed || !strings.Contains(errs, "done;") || !strings.Contains(errs, "history write failed") {
				t.Fatalf("partial reset hidden: %d %s", code, errs)
			}
			if _, err := os.Lstat(filepath.Join(target, "session")); !os.IsNotExist(err) {
				t.Fatalf("session not actually reset: %v", err)
			}
		})
	}
}

func TestSessionResetAcceptsAnAntigravityTarget(t *testing.T) {
	path, target := sessionResetFixture(t, func(text string) string {
		return text[:strings.Index(text, "  adapter: custom")] + "  adapter: antigravity\n  antigravity:\n    cli: absent-example-agy\n    workdir: .\n    model: gemini-4-carbon\n"
	})
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	code, out, errs := runKeepgoing("session", "reset", "-c", path, "--json", "--note", "fictional reason")
	var report sessionResetReport
	if code != exitOK || json.Unmarshal([]byte(out), &report) != nil || report.Type != "session_reset" || report.Target != "primary" || report.HadSession || report.By != "terminal" {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	events, _ := os.ReadFile(filepath.Join(filepath.Dir(path), "state", "runs.jsonl"))
	if !strings.Contains(string(events), `"event":"session_reset"`) || !strings.Contains(string(events), `"hadSession":false`) || !strings.Contains(string(events), "fictional reason") {
		t.Fatalf("event log: %s", events)
	}
	if entries, err := os.ReadDir(target); err == nil {
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".lock") {
				t.Fatalf("a reset before any turn left %s", entry.Name())
			}
		}
	}
}

func TestSessionResetForgetsAnAntigravityConversation(t *testing.T) {
	path, target := sessionResetFixture(t, func(text string) string {
		return text[:strings.Index(text, "  adapter: custom")] + "  adapter: antigravity\n  antigravity:\n    cli: absent-example-agy\n    workdir: .\n    model: gemini-4-carbon\n"
	})
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	turn := strings.Repeat("0123456789abcdef", 4)
	turnDir := filepath.Join(target, "acp-turns", turn)
	if err := os.MkdirAll(turnDir, 0o700); err != nil {
		t.Fatal(err)
	}
	saved := `{"version":1,"sessionId":"fictional-session-1"}` + "\n"
	for name, content := range map[string]string{
		filepath.Join(target, "acp-session.json"):      saved,
		filepath.Join(target, "acp-turn.json"):         `{"version":1,"turn":"` + turn + `"}` + "\n",
		filepath.Join(turnDir, "acp-pending.json"):     `{"version":1,"turn":"` + turn + `","stopKey":"` + strings.Repeat("fedcba9876543210", 4) + `"}` + "\n",
		filepath.Join(turnDir, "acp-not-started.json"): `{"version":1,"turn":"` + turn + `"}` + "\n",
	} {
		writeCustom(t, name, content, 0o600)
	}
	if code, _, errs := runKeepgoing("await-user", "-c", path, "--note", "fictional question"); code != exitOK {
		t.Fatal(errs)
	}
	reset := func(wantHad bool) {
		t.Helper()
		code, out, errs := runKeepgoing("session", "reset", "-c", path, "--json")
		var report sessionResetReport
		if code != exitOK || json.Unmarshal([]byte(out), &report) != nil || report.Target != "primary" || report.HadSession != wantHad || len(report.Holds) != 1 || report.Holds[0] != "awaitingUser" {
			t.Fatalf("%d %s %s", code, out, errs)
		}
		if _, err := os.Stat(filepath.Join(target, "acp-session.json")); !os.IsNotExist(err) {
			t.Fatalf("the conversation is still saved: %v", err)
		}
	}
	reset(true)
	if marker, err := os.ReadFile(filepath.Join(target, "acp-session-reset.json")); err != nil || !strings.Contains(string(marker), turn) {
		t.Fatalf("reset record: %s %v", marker, err)
	}
	_, status, _ := runKeepgoing("status", "-c", path, "--json")
	if !strings.Contains(status, `"awaitingUser": true`) {
		t.Fatalf("the hold was cleared: %s", status)
	}
	runKeepgoing("resume", "-c", path)
	runKeepgoing("tick", "-c", path, "--dry-run")
	if _, err := os.Stat(filepath.Join(target, "acp-session.json")); !os.IsNotExist(err) {
		t.Fatalf("a check restored the forgotten conversation: %v", err)
	}
	runKeepgoing("await-user", "-c", path, "--note", "fictional question")
	writeCustom(t, filepath.Join(target, "acp-session.json"), saved, 0o600)
	reset(true)
	reset(false)
	events, _ := os.ReadFile(filepath.Join(filepath.Dir(path), "state", "runs.jsonl"))
	if strings.Count(string(events), `"event":"session_reset"`) != 3 || strings.Count(string(events), `"hadSession":true`) != 2 || strings.Contains(string(events), "fictional-session-1") {
		t.Fatalf("event log: %s", events)
	}
}

func TestSessionResetForgetsAGenericACPSession(t *testing.T) {
	path, target := sessionResetFixture(t, func(text string) string {
		return text[:strings.Index(text, "  adapter: custom")] + "  adapter: acp\n  acp:\n    command: [absent-example-acp-agent, --stdio]\n    workdir: .\n"
	})
	if err := os.RemoveAll(target); err != nil {
		t.Fatal(err)
	}
	turn := strings.Repeat("0123456789abcdef", 4)
	turnDir := filepath.Join(target, "acp-turns", turn)
	if err := os.MkdirAll(turnDir, 0o700); err != nil {
		t.Fatal(err)
	}
	saved := `{"version":1,"sessionId":"fictional-session-1"}` + "\n"
	for name, content := range map[string]string{
		filepath.Join(target, "acp-session.json"):      saved,
		filepath.Join(target, "acp-turn.json"):         `{"version":1,"turn":"` + turn + `"}` + "\n",
		filepath.Join(turnDir, "acp-pending.json"):     `{"version":1,"turn":"` + turn + `","stopKey":"` + strings.Repeat("fedcba9876543210", 4) + `"}` + "\n",
		filepath.Join(turnDir, "acp-not-started.json"): `{"version":1,"turn":"` + turn + `"}` + "\n",
	} {
		writeCustom(t, name, content, 0o600)
	}
	if code, _, errs := runKeepgoing("await-user", "-c", path, "--note", "fictional question"); code != exitOK {
		t.Fatal(errs)
	}
	reset := func(wantHad bool) {
		t.Helper()
		code, out, errs := runKeepgoing("session", "reset", "-c", path, "--json")
		var report sessionResetReport
		if code != exitOK || json.Unmarshal([]byte(out), &report) != nil || report.Target != "primary" || report.HadSession != wantHad || len(report.Holds) != 1 || report.Holds[0] != "awaitingUser" {
			t.Fatalf("%d %s %s", code, out, errs)
		}
		if _, err := os.Stat(filepath.Join(target, "acp-session.json")); !os.IsNotExist(err) {
			t.Fatalf("the conversation is still saved: %v", err)
		}
	}
	reset(true)
	if marker, err := os.ReadFile(filepath.Join(target, "acp-session-reset.json")); err != nil || !strings.Contains(string(marker), turn) {
		t.Fatalf("reset record: %s %v", marker, err)
	}
	_, status, _ := runKeepgoing("status", "-c", path, "--json")
	if !strings.Contains(status, `"awaitingUser": true`) {
		t.Fatalf("the hold was cleared: %s", status)
	}
	runKeepgoing("resume", "-c", path)
	runKeepgoing("tick", "-c", path, "--dry-run")
	if _, err := os.Stat(filepath.Join(target, "acp-session.json")); !os.IsNotExist(err) {
		t.Fatalf("a check restored the forgotten conversation: %v", err)
	}
	runKeepgoing("await-user", "-c", path, "--note", "fictional question")
	writeCustom(t, filepath.Join(target, "acp-session.json"), saved, 0o600)
	reset(true)
	reset(false)
	events, _ := os.ReadFile(filepath.Join(filepath.Dir(path), "state", "runs.jsonl"))
	if strings.Count(string(events), `"event":"session_reset"`) != 3 || strings.Count(string(events), `"hadSession":true`) != 2 || strings.Contains(string(events), "fictional-session-1") {
		t.Fatalf("event log: %s", events)
	}
}
