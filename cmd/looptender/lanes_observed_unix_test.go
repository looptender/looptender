//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/ciwait"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/supervise"
	"github.com/looptender/looptender/internal/testexec"
)

const (
	observedOwnSession   = "00000000-0000-4000-8000-0000000000aa"
	observedOtherSession = "00000000-0000-4000-8000-0000000000bb"
)

func observedEvent(typ string, seq int, at time.Time, data map[string]any) string {
	if data == nil {
		data = map[string]any{}
	}
	b, err := json.Marshal(map[string]any{
		"protocol": 1, "id": "01JD0000000000000000000000", "type": typ, "time": at.UTC().Format("2006-01-02T15:04:05.000Z"), "tier": 0,
		"harness": map[string]any{"name": "claude-code", "version": "2.1.0"},
		"session": map[string]any{"id": observedOwnSession, "seq": seq},
		"privacy": map[string]any{"rulesets": []string{}, "pii": false},
		"data":    data,
	})
	if err != nil {
		panic(err)
	}
	return string(b) + "\n"
}

func TestObservedCoordinatorLanesEndToEnd(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv(claudeCodeSessionVar, "")
	f := newFixture(t)
	fake := filepath.Join(f.dir, "fake")
	os.Mkdir(fake, 0o700)
	claude := filepath.Join(f.dir, "bin", "claude-lanes")
	testexec.Script(t, claude, fmt.Sprintf(fakeLaneClaude, fake))
	sessionpipe := filepath.Join(f.dir, "bin", "sessionpipe-marker")
	testexec.Script(t, sessionpipe, fmt.Sprintf("#!/bin/sh\necho \"$@\" >> %s/sessionpipe-calls\n", fake))
	repo := filepath.Join(f.dir, "repo")
	gitInit(t, repo)
	events := filepath.Join(f.dir, "events.jsonl")
	now := time.Now()
	write(t, events, observedEvent("session.started", 1, now.Add(-2*time.Minute), nil)+
		observedEvent("turn.started", 2, now.Add(-time.Minute), nil)+
		observedEvent("turn.ended", 3, now.Add(-30*time.Second), map[string]any{"reason": "stop"}), 0o600)
	body := func(session string) string {
		return fmt.Sprintf("version: 1\nloop:\n  name: example-observed\n  state_dir: observed-state\n  adapter: sessionpipe\n  sessionpipe: {session: %q, events_file: %s, cli: %s}\n  progress: {repositories: [%s]}\n  lane_routes:\n    - id: lane-docs\n      adapter: claude\n      claude: {workdir: %s, cli: %s}\n",
			session, events, sessionpipe, repo, repo, claude)
	}
	cfg := filepath.Join(f.dir, "observed.yaml")
	write(t, cfg, body("claude-code:"+observedOwnSession), 0o600)
	codexCfg := filepath.Join(f.dir, "observed-codex.yaml")
	write(t, codexCfg, strings.Replace(body("codex:"+observedOwnSession), "observed-state", "observed-codex-state", 1), 0o600)
	stateDir := filepath.Join(f.dir, "observed-state")
	brief := filepath.Join(f.dir, "brief.md")
	write(t, brief, "Fictional brief: update the example docs page.\n", 0o600)

	prevPerson, prevAdmit, prevPoll := lanesEnableByPerson, lanesAdmitted, lanesWaitPoll
	t.Cleanup(func() { lanesEnableByPerson, lanesAdmitted, lanesWaitPoll = prevPerson, prevAdmit, prevPoll })
	lanesAdmitted = func() (bool, string) { return true, "admitted" }
	lanesEnableByPerson = func() bool { return true }
	lanesWaitPoll = 20 * time.Millisecond

	cli := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := run(context.Background(), args, &out, &errb)
		return code, out.String(), errb.String()
	}
	spawn := func(id, route string) []string {
		return []string{"lanes", "spawn", "-c", cfg, "--id", id, "--route", route, "--repo", repo, "--base", "main", "--branch", "lt/" + id, "--prompt-file", brief}
	}

	if code, _, errs := cli("lanes", "enable", "-c", codexCfg, "--max-active", "1", "--max-per-day", "4", "--yes"); code != exitFailed || !strings.Contains(errs, "Claude Code session only") {
		t.Fatalf("enable for an observed Codex session: %d %s", code, errs)
	}
	code, out, errs := cli("lanes", "enable", "-c", cfg, "--max-active", "1", "--max-per-day", "4", "--yes")
	if code != exitOK {
		t.Fatalf("enable: %d %s %s", code, out, errs)
	}
	for _, want := range []string{
		"Lane provider   claude-code, the provider of the lane routes you configured",
		"Routes          lane-docs (claude), a lane route: used for lanes only, not a route of the loop",
		"Own session     the session whose CLAUDE_CODE_SESSION_ID equals the ID in sessionpipe.session",
		"Finished lanes  read with lanes wait, lanes list and lanes show; nothing is sent to the",
		"Caps            1 running, 4 a day",
		chatPasteHeading, " lanes spawn -c ", " lanes wait -c ", "its --route is lane-docs)", "The Looptender loop for this chat is ",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("the review lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "primary") {
		t.Fatalf("the review offers the observed session as a lane route:\n%s", out)
	}

	if code, _, errs := cli(spawn("docs", "primary")...); code != exitFailed || !strings.Contains(errs, "not supported") {
		t.Fatalf("spawn on the observed session's own route: %d %s", code, errs)
	}
	if code, _, errs := cli(spawn("docs", "absent")...); code != exitUsage || !strings.Contains(errs, "lane route") {
		t.Fatalf("spawn on an unconfigured route: %d %s", code, errs)
	}
	t.Setenv(claudeCodeSessionVar, observedOtherSession)
	if code, _, errs := cli(spawn("docs", "lane-docs")...); code != exitFailed || !strings.Contains(errs, "only for the observed loop it is the session of") {
		t.Fatalf("spawn from another Claude Code session: %d %s", code, errs)
	}
	t.Setenv(claudeCodeSessionVar, observedOwnSession)
	if code, _, errs := cli(spawn("docs", "lane-docs")...); code != exitFailed || !strings.Contains(errs, "control state") {
		t.Fatalf("spawn from the own session before the loop is enabled: %d %s", code, errs)
	}
	if code, out, errs := cli("enable", "-c", cfg); code != exitOK {
		t.Fatalf("enable loop: %d %s %s", code, out, errs)
	}
	for _, control := range []string{"pause", "stop"} {
		if code, out, errs := cli(control, "-c", cfg); code != exitOK {
			t.Fatalf("%s: %d %s %s", control, code, out, errs)
		}
		if code, _, errs := cli(spawn("docs", "lane-docs")...); code != exitFailed || !strings.Contains(errs, "cannot start lanes in that state") {
			t.Fatalf("spawn from the own session after %s: %d %s", control, code, errs)
		}
		if control == "stop" {
			t.Setenv(claudeCodeSessionVar, "")
			if code, _, errs := cli(spawn("docs", "lane-docs")...); code != exitFailed || !strings.Contains(errs, "looptender resume -c "+cfg) {
				t.Fatalf("spawn from a person's terminal on a stopped loop: %d %s", code, errs)
			}
			t.Setenv(claudeCodeSessionVar, observedOwnSession)
		}
		if code, out, errs := cli("resume", "-c", cfg); code != exitOK {
			t.Fatalf("resume after %s: %d %s %s", control, code, out, errs)
		}
	}
	if f, _, err := nativelane.Load(stateDir); err != nil || len(f.Lanes) != 0 {
		t.Fatalf("a refused spawn left a lane: %+v %v", f.Lanes, err)
	}

	if code, out, errs := cli("lanes", "wait", "-c", cfg); code != exitSkipped || !strings.Contains(out, "nothing to wait for") {
		t.Fatalf("wait with no lane: %d %s %s", code, out, errs)
	}
	if code, out, errs := cli(spawn("docs", "lane-docs")...); code != exitOK || !strings.Contains(out, "lane docs running on route lane-docs") {
		t.Fatalf("spawn from the own session: %d %s %s", code, out, errs)
	}
	waitUntil(t, "the lane's turn to start", func() bool { _, err := os.Stat(filepath.Join(fake, "lane-pwd")); return err == nil })
	if code, _, errs := cli(spawn("tests", "lane-docs")...); code != exitSkipped {
		t.Fatalf("a second lane above the cap: %d %s", code, errs)
	}
	if code, _, errs := cli("lanes", "wait", "-c", cfg, "--timeout", "150ms"); code != ciwait.ExitTimeout || !strings.Contains(errs, "run it again") {
		t.Fatalf("wait while the lane runs: %d %s", code, errs)
	}

	type waited struct {
		code      int
		out, errs string
	}
	done := make(chan waited, 1)
	go func() {
		code, out, errs := cli("lanes", "wait", "-c", cfg, "--timeout", "2m")
		done <- waited{code, out, errs}
	}()
	write(t, filepath.Join(fake, "release"), "", 0o600)
	waitUntil(t, "the lane's turn to end", func() bool {
		st, err := runner.Dir(nativelane.TurnDir(stateDir, "docs")).Status()
		return err == nil && st.Phase == runner.Finished
	})
	select {
	case w := <-done:
		t.Fatalf("wait returned before a check recorded the lane: %+v", w)
	case <-time.After(200 * time.Millisecond):
	}
	if code, out, errs := cli("tick", "-c", cfg); code != exitOK {
		t.Fatalf("tick: %d %s %s", code, out, errs)
	}
	select {
	case w := <-done:
		if want := "Looptender lane docs: settled, outcome complete. Details: looptender lanes show -c " + cfg + " docs\n"; w.code != exitOK || w.out != want {
			t.Fatalf("wait: %d %q %s, want %q", w.code, w.out, w.errs, want)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("wait did not return after the lane settled")
	}
	if code, out, _ := cli("lanes", "wait", "-c", cfg, "docs"); code != exitOK || !strings.Contains(out, "Looptender lane docs: settled") {
		t.Fatalf("wait for a named lane that already ended: %d %s", code, out)
	}
	if code, _, errs := cli("lanes", "wait", "-c", cfg, "absent"); code != exitFailed || !strings.Contains(errs, `no lane "absent"`) {
		t.Fatalf("wait for an unknown lane: %d %s", code, errs)
	}

	if code, out, errs := cli("pause", "-c", cfg); code != exitOK {
		t.Fatalf("pause: %d %s %s", code, out, errs)
	}
	t.Setenv(claudeCodeSessionVar, "")
	if code, out, errs := cli(spawn("person", "lane-docs")...); code != exitOK || !strings.Contains(out, "lane person running on route lane-docs") ||
		!strings.Contains(out, `the loop's control state is "paused"; the lane started because a person ran this command`) {
		t.Fatalf("spawn from a person's terminal on a paused loop: %d %s %s", code, out, errs)
	}
	t.Setenv(claudeCodeSessionVar, observedOwnSession)
	waitUntil(t, "the person's lane to end", func() bool {
		st, err := runner.Dir(nativelane.TurnDir(stateDir, "person")).Status()
		return err == nil && st.Phase == runner.Finished
	})
	if code, out, errs := cli("resume", "-c", cfg); code != exitOK {
		t.Fatalf("resume: %d %s %s", code, out, errs)
	}
	for range 2 {
		if code, out, errs := cli("tick", "-c", cfg); code != exitOK {
			t.Fatalf("tick: %d %s %s", code, out, errs)
		}
	}
	if b, err := os.ReadFile(filepath.Join(fake, "sessionpipe-calls")); err == nil {
		t.Fatalf("sessionpipe was run:\n%s", b)
	}
	if _, err := os.Stat(filepath.Join(fake, "parent-prompts")); err == nil {
		t.Fatal("a prompt was sent outside the lane")
	}
	code, out, _ = cli("lanes", "show", "-c", cfg, "--json", "docs")
	var shown struct {
		Lane struct {
			State, Route string
			Announced    bool
		}
	}
	if code != exitOK || json.Unmarshal([]byte(out), &shown) != nil || shown.Lane.State != "settled" || shown.Lane.Route != "lane-docs" || shown.Lane.Announced {
		t.Fatalf("show: %d %s", code, out)
	}
}

func TestAnObservedCoordinatorRequestsACodexLaneAndTheSupervisorStartsIt(t *testing.T) {
	t.Setenv(claudeCodeSessionVar, "")
	f := newFixture(t)
	fake := filepath.Join(f.dir, "fake")
	os.Mkdir(fake, 0o700)
	codex := filepath.Join(f.dir, "bin", "codex-lanes")
	testexec.Script(t, codex, fmt.Sprintf(fakeLaneCodex, fake))
	repo := filepath.Join(f.dir, "repo")
	gitInit(t, repo)
	events := filepath.Join(f.dir, "events.jsonl")
	now := time.Now()
	write(t, events, observedEvent("session.started", 1, now.Add(-2*time.Minute), nil)+
		observedEvent("turn.started", 2, now.Add(-time.Minute), nil), 0o600)
	cfg := filepath.Join(f.dir, "observed.yaml")
	write(t, cfg, fmt.Sprintf("version: 1\nloop:\n  name: example-observed\n  state_dir: observed-state\n  adapter: sessionpipe\n  sessionpipe: {session: %q, events_file: %s}\n  progress: {repositories: [%s]}\n  lane_routes:\n    - id: lane-codex\n      adapter: codex\n      codex: {workdir: %s, cli: %s, model: example-model, sandbox: workspace-write}\n",
		"claude-code:"+observedOwnSession, events, repo, repo, codex), 0o600)
	stateDir := filepath.Join(f.dir, "observed-state")
	brief := filepath.Join(f.dir, "brief.md")
	write(t, brief, "Fictional brief: update the example docs page.\n", 0o600)
	prevPerson, prevAdmit, prevLoad, prevPoll := lanesEnableByPerson, lanesAdmitted, supervise.LaneStartAdmitted, lanesWaitPoll
	t.Cleanup(func() {
		lanesEnableByPerson, lanesAdmitted, supervise.LaneStartAdmitted, lanesWaitPoll = prevPerson, prevAdmit, prevLoad, prevPoll
	})
	lanesAdmitted = func() (bool, string) { return true, "admitted" }
	supervise.LaneStartAdmitted = func() bool { return true }
	lanesEnableByPerson = func() bool { return true }
	lanesWaitPoll = 20 * time.Millisecond
	cli := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := run(context.Background(), args, &out, &errb)
		return code, out.String(), errb.String()
	}
	spawn := []string{"lanes", "spawn", "-c", cfg, "--id", "docs", "--route", "lane-codex", "--repo", repo, "--base", "main", "--branch", "lt/docs", "--prompt-file", brief}

	code, out, errs := cli("lanes", "enable", "-c", cfg, "--max-active", "1", "--max-per-day", "4", "--yes")
	if code != exitOK || !strings.Contains(out, "Lane provider   codex, the provider of the lane routes you configured") ||
		!strings.Contains(out, "this loop's supervisor, when the observed session asks") ||
		!strings.Contains(out, "Looptender adds no folder to a session it did not start") || strings.Contains(out, "next new Codex session") {
		t.Fatalf("enable: %d %s %s", code, out, errs)
	}
	t.Setenv(claudeCodeSessionVar, observedOwnSession)
	for _, step := range []string{"enable", "pause"} {
		if code, out, errs := cli(step, "-c", cfg); code != exitOK {
			t.Fatalf("%s: %d %s %s", step, code, out, errs)
		}
	}
	if code, out, errs := cli(spawn...); code != exitOK || !strings.Contains(out, "lane docs requested on route lane-codex") {
		t.Fatalf("request: %d %s %s", code, out, errs)
	}
	cli("tick", "-c", cfg)
	if _, err := os.Stat(nativelane.LaneDir(stateDir, "docs")); err == nil || checkedPendingCount(t, stateDir) != 1 {
		t.Fatal("a paused loop's check started the requested lane")
	}
	if code, out, errs := cli("resume", "-c", cfg); code != exitOK {
		t.Fatalf("resume: %d %s %s", code, out, errs)
	}
	if code, _, errs := cli("lanes", "wait", "-c", cfg, "--timeout", "100ms"); code != ciwait.ExitTimeout {
		t.Fatalf("wait for a requested lane: %d %s", code, errs)
	}
	if code, out, errs := cli("tick", "-c", cfg); code != exitOK {
		t.Fatalf("tick: %d %s %s", code, out, errs)
	}
	if _, err := os.Stat(nativelane.LaneDir(stateDir, "docs")); err != nil || checkedPendingCount(t, stateDir) != 0 {
		t.Fatalf("the supervisor did not start the request: %v", err)
	}
	waitUntil(t, "the lane's turn to end", func() bool {
		st, err := runner.Dir(nativelane.TurnDir(stateDir, "docs")).Status()
		return err == nil && st.Phase == runner.Finished
	})
	if code, out, errs := cli("tick", "-c", cfg); code != exitOK {
		t.Fatalf("tick: %d %s %s", code, out, errs)
	}
	if code, out, errs := cli("lanes", "wait", "-c", cfg, "docs"); code != exitOK || !strings.Contains(out, "Looptender lane docs: settled, outcome complete") {
		t.Fatalf("wait: %d %s %s", code, out, errs)
	}
	if f, _, err := nativelane.Load(stateDir); err != nil || len(f.Lanes) != 1 || f.Lanes[0].Route != "lane-codex" || f.Lanes[0].AnnouncedAt != nil {
		t.Fatalf("lanes record: %+v %v", f.Lanes, err)
	}
	if _, err := os.Stat(filepath.Join(fake, "parent-prompts")); err == nil {
		t.Fatal("a prompt was sent outside the lane")
	}
}
