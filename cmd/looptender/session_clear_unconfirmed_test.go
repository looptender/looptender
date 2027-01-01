package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/state"
)

func TestSessionClearUnconfirmedAntigravity(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "project")
	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "looptender.yaml")
	cfgYAML := "version: 1\nloop:\n  name: example-antigravity\n  state_dir: " + stateDir + "\n  adapter: antigravity\n  antigravity:\n    workdir: " + project + "\n  prompt: Fictional task.\n"
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	ctl := control.File{Enabled: false, AwaitingUser: true}
	if err := control.Save(stateDir, ctl); err != nil {
		t.Fatal(err)
	}

	targetDir := filepath.Join(stateDir, "targets", "primary")
	turnID := strings.Repeat("0123456789abcdef", 4)
	stopKey := strings.Repeat("fedcba9876543210", 4)
	turnDir := filepath.Join(targetDir, "acp-turns", turnID)
	if err := os.MkdirAll(turnDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sessionBytes := []byte(`{"version":1,"sessionId":"fictional-session-1"}` + "\n")
	if err := os.WriteFile(filepath.Join(targetDir, "acp-session.json"), sessionBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetDir, "acp-turn.json"), []byte(`{"version":1,"turn":"`+turnID+`"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(turnDir, "acp-pending.json"), []byte(`{"version":1,"turn":"`+turnID+`","stopKey":"`+stopKey+`"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"session", "clear-unconfirmed", "--dry-run", "-c", cfgPath}, &out, &errOut)
	if code != exitUsage || !strings.Contains(errOut.String(), "does not support --dry-run") {
		t.Fatalf("dry-run: code=%d err=%q", code, errOut.String())
	}
	if _, err := os.Stat(filepath.Join(turnDir, "acp-cleared.json")); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote acp-cleared.json")
	}

	t.Setenv(control.SupervisedLoopVar, stateDir)
	out.Reset()
	errOut.Reset()
	code = run(context.Background(), []string{"session", "clear-unconfirmed", "-c", cfgPath}, &out, &errOut)
	if code != exitUsage {
		t.Fatalf("supervised caller: code=%d err=%q", code, errOut.String())
	}
	t.Setenv(control.SupervisedLoopVar, "")

	out.Reset()
	errOut.Reset()
	code = run(context.Background(), []string{"session", "clear-unconfirmed", "--json", "-c", cfgPath}, &out, &errOut)
	if code != exitOK {
		t.Fatalf("clear-unconfirmed: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	var report sessionClearUnconfirmedReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("decode report: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), `"cleared": true`) || report.Type != "session_clear_unconfirmed" || report.Loop != "example-antigravity" || report.Target != "primary" || report.By != "terminal" {
		t.Fatalf("unexpected report: %+v", report)
	}
	if len(report.Holds) != 2 || report.Holds[0] != "disabled" || report.Holds[1] != "awaitingUser" {
		t.Fatalf("unexpected holds: %+v", report.Holds)
	}
	if _, err := os.Stat(filepath.Join(turnDir, "acp-cleared.json")); err != nil {
		t.Fatalf("expected acp-cleared.json: %v", err)
	}
	gotSession, err := os.ReadFile(filepath.Join(targetDir, "acp-session.json"))
	if err != nil || !bytes.Equal(gotSession, sessionBytes) {
		t.Fatalf("acp-session.json was modified or lost: %q %v", gotSession, err)
	}
	gotCtl, err := control.Load(stateDir)
	if err != nil || gotCtl.Enabled || !gotCtl.AwaitingUser {
		t.Fatalf("holds were not preserved: %+v %v", gotCtl, err)
	}

	out.Reset()
	errOut.Reset()
	recorded := clearUnconfirmedHistory(t, stateDir)
	if !strings.Contains(recorded, `"event":"session_clear_unconfirmed"`) || !strings.Contains(recorded, `"operation":"session_clear_unconfirmed_by_terminal"`) {
		t.Fatalf("the clearing was not recorded: %s", recorded)
	}
	code = run(context.Background(), []string{"session", "clear-unconfirmed", "--json", "-c", cfgPath}, &out, &errOut)
	report = sessionClearUnconfirmedReport{}
	if err := json.Unmarshal(out.Bytes(), &report); code != exitOK || err != nil {
		t.Fatalf("second clear-unconfirmed: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	if strings.Contains(report.Message, "turn cleared") || !strings.Contains(out.String(), `"cleared": false`) || !strings.Contains(report.Message, "nothing to clear for primary") {
		t.Fatalf("second clear-unconfirmed says %q", report.Message)
	}
	if after := clearUnconfirmedHistory(t, stateDir); after != recorded {
		t.Fatalf("clearing nothing was recorded:\n%s", after)
	}
}

func clearUnconfirmedHistory(t *testing.T, stateDir string) string {
	t.Helper()
	var all strings.Builder
	for _, name := range []string{state.LogName, incident.FileName} {
		b, err := os.ReadFile(filepath.Join(stateDir, name))
		if err != nil {
			t.Fatal(err)
		}
		all.Write(b)
	}
	return all.String()
}

func TestSessionClearUnconfirmedRejectsNonAntigravityAndFreshTarget(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "project")
	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}

	codexCfg := filepath.Join(dir, "codex.yaml")
	if err := os.WriteFile(codexCfg, []byte("version: 1\nloop:\n  name: example-codex\n  state_dir: "+stateDir+"\n  adapter: codex\n  codex:\n    workdir: "+project+"\n  prompt: Fictional task.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"session", "clear-unconfirmed", "-c", codexCfg}, &out, &errOut)
	if code != exitUsage || !strings.Contains(errOut.String(), "applies to an Antigravity or generic ACP target") {
		t.Fatalf("non-antigravity: code=%d err=%q", code, errOut.String())
	}

	freshState := filepath.Join(dir, "fresh-state")
	if err := os.MkdirAll(freshState, 0o700); err != nil {
		t.Fatal(err)
	}
	agyCfg := filepath.Join(dir, "agy.yaml")
	if err := os.WriteFile(agyCfg, []byte("version: 1\nloop:\n  name: example-fresh\n  state_dir: "+freshState+"\n  adapter: antigravity\n  antigravity:\n    workdir: "+project+"\n  prompt: Fictional task.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	code = run(context.Background(), []string{"session", "clear-unconfirmed", "-c", agyCfg}, &out, &errOut)
	if code != exitFailed {
		t.Fatalf("fresh target: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
}

func TestSessionClearUnconfirmedGenericACP(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "project")
	stateDir := filepath.Join(dir, "state")
	for _, d := range []string{project, stateDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cfgPath := filepath.Join(dir, "looptender.yaml")
	cfgYAML := "version: 1\nloop:\n  name: example-acp\n  state_dir: " + stateDir + "\n  adapter: acp\n  acp:\n    command: [absent-example-acp-agent, --stdio]\n    workdir: " + project + "\n  prompt: Fictional task.\n"
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := control.Save(stateDir, control.File{Enabled: false, AwaitingUser: true}); err != nil {
		t.Fatal(err)
	}
	targetDir := filepath.Join(stateDir, "targets", "primary")
	turnID := strings.Repeat("0123456789abcdef", 4)
	turnDir := filepath.Join(targetDir, "acp-turns", turnID)
	if err := os.MkdirAll(turnDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sessionBytes := []byte(`{"version":1,"sessionId":"fictional-session-1"}` + "\n")
	for name, content := range map[string][]byte{
		filepath.Join(targetDir, "acp-session.json"): sessionBytes,
		filepath.Join(targetDir, "acp-turn.json"):    []byte(`{"version":1,"turn":"` + turnID + `"}` + "\n"),
		filepath.Join(turnDir, "acp-pending.json"):   []byte(`{"version":1,"turn":"` + turnID + `","stopKey":"` + strings.Repeat("fedcba9876543210", 4) + `"}` + "\n"),
	} {
		if err := os.WriteFile(name, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"session", "reset", "-c", cfgPath}, &out, &errOut); code != exitFailed || !strings.Contains(errOut.String(), "session clear-unconfirmed") {
		t.Fatalf("reset beside an unconfirmed start: code=%d err=%q", code, errOut.String())
	}
	t.Setenv(control.SupervisedLoopVar, stateDir)
	out.Reset()
	errOut.Reset()
	if code := run(context.Background(), []string{"session", "clear-unconfirmed", "-c", cfgPath}, &out, &errOut); code != exitUsage {
		t.Fatalf("supervised caller: code=%d err=%q", code, errOut.String())
	}
	t.Setenv(control.SupervisedLoopVar, "")
	out.Reset()
	errOut.Reset()
	code := run(context.Background(), []string{"session", "clear-unconfirmed", "--json", "-c", cfgPath}, &out, &errOut)
	var report sessionClearUnconfirmedReport
	if code != exitOK || json.Unmarshal(out.Bytes(), &report) != nil || report.Type != "session_clear_unconfirmed" || report.Target != "primary" || report.By != "terminal" || len(report.Holds) != 2 {
		t.Fatalf("clear-unconfirmed: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	if _, err := os.Stat(filepath.Join(turnDir, "acp-cleared.json")); err != nil {
		t.Fatalf("expected acp-cleared.json: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(targetDir, "acp-session.json")); err != nil || !bytes.Equal(got, sessionBytes) {
		t.Fatalf("the saved session was changed: %q %v", got, err)
	}
	if ctl, err := control.Load(stateDir); err != nil || ctl.Enabled || !ctl.AwaitingUser {
		t.Fatalf("holds were not preserved: %+v %v", ctl, err)
	}
	out.Reset()
	errOut.Reset()
	if code := run(context.Background(), []string{"session", "reset", "-c", cfgPath}, &out, &errOut); code != exitOK {
		t.Fatalf("reset after clearing: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	if _, err := os.Stat(filepath.Join(targetDir, "acp-session.json")); !os.IsNotExist(err) {
		t.Fatalf("the session is still saved: %v", err)
	}
}

func TestSessionClearUnconfirmedAndResetGrokBuildACP(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "project")
	stateDir := filepath.Join(dir, "state")
	for _, d := range []string{project, stateDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cfgPath := filepath.Join(dir, "looptender.yaml")
	cfgYAML := "version: 1\nloop:\n  name: example-grok\n  state_dir: " + stateDir + "\n  adapter: cursor\n  cursor:\n    transport: acp\n    cli: absent-example-grok\n    workdir: " + project + "\n  prompt: Fictional task.\n"
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := control.Save(stateDir, control.File{Enabled: false, AwaitingUser: true}); err != nil {
		t.Fatal(err)
	}
	targetDir := filepath.Join(stateDir, "targets", "primary")
	turnID := strings.Repeat("0123456789abcdef", 4)
	turnDir := filepath.Join(targetDir, "acp-turns", turnID)
	if err := os.MkdirAll(turnDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sessionBytes := []byte(`{"version":1,"sessionId":"fictional-session-1"}` + "\n")
	for name, content := range map[string][]byte{
		filepath.Join(targetDir, "acp-session.json"): sessionBytes,
		filepath.Join(targetDir, "acp-grok-home"):    []byte("/example/grok-home\n"),
		filepath.Join(targetDir, "acp-turn.json"):    []byte(`{"version":1,"turn":"` + turnID + `"}` + "\n"),
		filepath.Join(turnDir, "acp-pending.json"):   []byte(`{"version":1,"turn":"` + turnID + `","stopKey":"` + strings.Repeat("fedcba9876543210", 4) + `"}` + "\n"),
	} {
		if err := os.WriteFile(name, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"session", "reset", "-c", cfgPath}, &out, &errOut); code != exitFailed || !strings.Contains(errOut.String(), "session clear-unconfirmed") {
		t.Fatalf("reset beside an unconfirmed start: code=%d err=%q", code, errOut.String())
	}
	t.Setenv(control.SupervisedLoopVar, stateDir)
	out.Reset()
	errOut.Reset()
	if code := run(context.Background(), []string{"session", "clear-unconfirmed", "-c", cfgPath}, &out, &errOut); code != exitUsage {
		t.Fatalf("supervised caller: code=%d err=%q", code, errOut.String())
	}
	t.Setenv(control.SupervisedLoopVar, "")
	out.Reset()
	errOut.Reset()
	code := run(context.Background(), []string{"session", "clear-unconfirmed", "--json", "-c", cfgPath}, &out, &errOut)
	var report sessionClearUnconfirmedReport
	if code != exitOK || json.Unmarshal(out.Bytes(), &report) != nil || report.Type != "session_clear_unconfirmed" || report.Target != "primary" || report.By != "terminal" || len(report.Holds) != 2 {
		t.Fatalf("clear-unconfirmed: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	if _, err := os.Stat(filepath.Join(turnDir, "acp-cleared.json")); err != nil {
		t.Fatalf("expected acp-cleared.json: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(targetDir, "acp-session.json")); err != nil || !bytes.Equal(got, sessionBytes) {
		t.Fatalf("the saved session was changed: %q %v", got, err)
	}
	if ctl, err := control.Load(stateDir); err != nil || ctl.Enabled || !ctl.AwaitingUser {
		t.Fatalf("holds were not preserved: %+v %v", ctl, err)
	}
	out.Reset()
	errOut.Reset()
	if code := run(context.Background(), []string{"session", "reset", "-c", cfgPath}, &out, &errOut); code != exitOK {
		t.Fatalf("reset after clearing: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	if _, err := os.Stat(filepath.Join(targetDir, "acp-session.json")); !os.IsNotExist(err) {
		t.Fatalf("the session is still saved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(targetDir, "acp-grok-home")); !os.IsNotExist(err) {
		t.Fatalf("the GROK_HOME recorded with the session is still there: %v", err)
	}
}

func TestSessionResetAcceptsAndClearUnconfirmedRefusesAPrintModeGrokBuildTarget(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "project")
	stateDir := filepath.Join(dir, "state")
	for _, d := range []string{project, stateDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cfgPath := filepath.Join(dir, "looptender.yaml")
	cfgYAML := "version: 1\nloop:\n  name: example-grok-print\n  state_dir: " + stateDir + "\n  adapter: cursor\n  cursor:\n    cli: absent-example-agent\n    workdir: " + project + "\n  prompt: Fictional task.\n"
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"session", "clear-unconfirmed", "-c", cfgPath}, &out, &errOut); code != exitUsage || !strings.Contains(errOut.String(), "cursor.transport: acp") {
		t.Fatalf("clear-unconfirmed: code=%d err=%q", code, errOut.String())
	}
	targetDir := filepath.Join(stateDir, "targets", "primary")
	if err := os.MkdirAll(targetDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetDir, "session"), []byte("00000000-0000-4000-8000-0000000000c1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, had := range []bool{true, false} {
		out.Reset()
		errOut.Reset()
		code := run(context.Background(), []string{"session", "reset", "--json", "-c", cfgPath}, &out, &errOut)
		var report sessionResetReport
		if code != exitOK || json.Unmarshal(out.Bytes(), &report) != nil || report.Target != "primary" || report.HadSession != had {
			t.Fatalf("reset: code=%d out=%q err=%q", code, out.String(), errOut.String())
		}
		if _, err := os.Stat(filepath.Join(targetDir, "session")); !os.IsNotExist(err) {
			t.Fatalf("the session is still saved: %v", err)
		}
	}
}
