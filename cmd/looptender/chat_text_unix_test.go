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

	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
)

func TestUsageListsTheLaneCommands(t *testing.T) {
	for _, want := range []string{"enable|disable", "spawn", "wait", "list", "show", "inventory", "cleanup"} {
		if strings.Count(usage, "\n  lanes "+want+" ") != 1 {
			t.Errorf("looptender --help does not list lanes %s once", want)
		}
	}
}

type observedLoops struct {
	*fixture
	events string
}

func newObservedLoops(t *testing.T) *observedLoops {
	t.Helper()
	f := newFixture(t)
	asPersonOutsideBB(t)
	dir, err := filepath.EvalSymlinks(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	f.dir = dir
	t.Chdir(f.dir)
	return &observedLoops{f, filepath.Join(f.dir, "events.jsonl")}
}

func (o *observedLoops) body(name, session, extra string) string {
	return fmt.Sprintf("version: 1\nloop:\n  name: %s\n  state_dir: %s-state\n  adapter: sessionpipe\n  sessionpipe: {session: %q, events_file: %s, cli: /example/absent/sessionpipe}\n%s", name, name, session, o.events, extra)
}

func (o *observedLoops) loop(name, session string) string {
	o.t.Helper()
	cfg := filepath.Join(o.dir, name+".yaml")
	write(o.t, cfg, o.body(name, session, ""), 0o600)
	return cfg
}

func (o *observedLoops) cli(want int, args ...string) string {
	o.t.Helper()
	var out, errb bytes.Buffer
	if code := run(context.Background(), args, &out, &errb); code != want {
		o.t.Fatalf("%v: exit %d, want %d: %s %s", args, code, want, out.String(), errb.String())
	}
	return out.String()
}

func TestContextHereFindsTheLoopThatObservesTheChat(t *testing.T) {
	for name, c := range map[string]struct{ variable, harness string }{
		"Claude Code": {"CLAUDE_CODE_SESSION_ID", "claude-code"},
		"Codex":       {"CODEX_SESSION_ID", "codex"},
	} {
		t.Run(name, func(t *testing.T) {
			o := newObservedLoops(t)
			cfg := o.loop("example-chat", c.harness+":"+observedOwnSession)
			o.cli(exitOK, "enable", "-c", cfg)
			t.Setenv(c.variable, observedOwnSession)
			before := snapshotTree(t, o.dir)
			code, v, text, errs := o.here()
			if code != exitOK || v.Outcome != hereOne || len(v.Loops) != 1 || v.Loops[0].Loop != "example-chat" || v.Loops[0].Config != cfg {
				t.Fatalf("%d %+v %s", code, v, errs)
			}
			if v.Caller.Source != sourceObserved || v.Caller.Session != c.harness+":"+observedOwnSession || v.Caller.Variable != c.variable || v.Caller.Workdir != "" {
				t.Errorf("caller %+v", v.Caller)
			}
			for _, want := range []string{"found:     loop example-chat observes this session\n", "for this chat:\n", "The Looptender loop for this chat is "} {
				if !strings.Contains(text, want) {
					t.Errorf("text lacks %q:\n%s", want, text)
				}
			}
			if strings.Contains(text, "lanes spawn") || strings.Contains(text, sessionpipe.ListenWords) {
				t.Errorf("lanes or wakes are offered though both are off:\n%s", text)
			}
			if after := snapshotTree(t, o.dir); after != before {
				t.Error("context --here changed files")
			}
		})
	}
}

func TestContextHereMatchesOnlyTheExactSession(t *testing.T) {
	for name, vars := range map[string]map[string]string{
		"another session":      {"CLAUDE_CODE_SESSION_ID": observedOtherSession},
		"a prefix of the ID":   {"CLAUDE_CODE_SESSION_ID": observedOwnSession[:8]},
		"the ID from Codex":    {"CODEX_SESSION_ID": observedOwnSession},
		"two sessions":         {"CLAUDE_CODE_SESSION_ID": observedOwnSession, "CODEX_SESSION_ID": observedOtherSession},
		"a BB thread":          {"CLAUDE_CODE_SESSION_ID": observedOwnSession, "BB_THREAD_ID": "thr_example1"},
		"a supervised session": {"CLAUDE_CODE_SESSION_ID": observedOwnSession, "LOOPTENDER_SUPERVISED_LOOP": "/example/state"},
		"no session":           {},
	} {
		t.Run(name, func(t *testing.T) {
			o := newObservedLoops(t)
			o.cli(exitOK, "enable", "-c", o.loop("example-chat", "claude-code:"+observedOwnSession))
			for k, v := range vars {
				t.Setenv(k, v)
			}
			code, v, text, errs := o.here()
			if code != exitOK || v.Outcome != hereNone || len(v.Loops) != 0 || strings.Contains(text, "example-chat") {
				t.Fatalf("%d %+v %s", code, v, errs)
			}
			if said := strings.Contains(text, "names two sessions, in CLAUDE_CODE_SESSION_ID and CODEX_SESSION_ID"); said != (name == "two sessions") {
				t.Errorf("two sessions reported: %v\n%s", said, text)
			}
		})
	}
}

func TestContextHereNamesBothLoopsThatObserveTheChat(t *testing.T) {
	o := newObservedLoops(t)
	for _, name := range []string{"example-one", "example-two"} {
		o.cli(exitOK, "enable", "-c", o.loop(name, "claude-code:"+observedOwnSession))
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", observedOwnSession)
	code, v, text, _ := o.here()
	if code != exitOK || v.Outcome != hereSeveral || len(v.Loops) != 2 || !strings.Contains(v.Text, "2 loops observe this session: ") || !strings.Contains(v.Text, hereTwoObserve) {
		t.Fatalf("%d %+v", code, v)
	}
	for _, want := range []string{"example-one (" + filepath.Join(o.dir, "example-one.yaml"), "example-two (" + filepath.Join(o.dir, "example-two.yaml")} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "for this chat:") {
		t.Errorf("one of two loops is offered as the chat's own:\n%s", text)
	}
}

func TestACheckRecordsTheObservedSession(t *testing.T) {
	o := newObservedLoops(t)
	cfg := o.loop("example-chat", "claude-code:"+observedOwnSession)
	o.cli(exitOK, "enable", "-c", cfg)
	if err := os.RemoveAll(filepath.Join(o.dir, "sessions")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", observedOwnSession)
	if _, v, _, _ := o.here(); v.Outcome != hereNone {
		t.Fatalf("found with no record: %+v", v)
	}
	var out, errb bytes.Buffer
	run(context.Background(), []string{"tick", "-c", cfg}, &out, &errb)
	if code, v, _, _ := o.here(); code != exitOK || v.Outcome != hereOne {
		t.Fatalf("not found after a check: %d %+v\n%s%s", code, v, out.String(), errb.String())
	}
	write(t, cfg, o.body("example-chat", "claude-code:"+observedOtherSession, ""), 0o600)
	if code, v, _, _ := o.here(); code != exitOK || v.Outcome != hereNone {
		t.Fatalf("a loop that now observes another session is found: %d %+v", code, v)
	}
}

func TestChatTextIsTrueForTheLoop(t *testing.T) {
	o := newObservedLoops(t)
	lanes := fmt.Sprintf("  progress: {repositories: [%s]}\n  lane_routes:\n    - id: lane-docs\n      adapter: claude\n      claude: {workdir: %s, cli: /example/claude}\n", o.dir, o.dir)
	wakes := "  prompt: Fictional text.\n"
	for name, c := range map[string]struct {
		session, extra  string
		send, lanesOn   bool
		wantLanes, wait bool
	}{
		"observed only":                    {session: "claude-code:" + observedOwnSession},
		"lane routes but lanes off":        {session: "claude-code:" + observedOwnSession, extra: lanes},
		"lanes on":                         {session: "claude-code:" + observedOwnSession, extra: lanes, lanesOn: true, wantLanes: true},
		"lanes on with the routes removed": {session: "claude-code:" + observedOwnSession, lanesOn: true},
		"wakes on":                         {session: "claude-code:" + observedOwnSession, extra: wakes, send: true, wait: true},
		"lanes and wakes on":               {session: "claude-code:" + observedOwnSession, extra: wakes + lanes, send: true, lanesOn: true, wantLanes: true, wait: true},
		"Codex with wakes on":              {session: "codex:" + observedOwnSession, extra: wakes, send: true},
	} {
		t.Run(name, func(t *testing.T) {
			loop := strings.ReplaceAll(strings.ReplaceAll(name, " ", "-"), "C", "c")
			body := o.body(loop, c.session, c.extra)
			if c.send {
				body = strings.Replace(body, "cli: /example", "send: wake_only, cli: /example", 1)
			}
			path := filepath.Join(o.dir, loop+".yaml")
			write(t, path, body, 0o600)
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if c.lanesOn {
				if err := nativelane.EnableWith(cfg.Loop.StateDir, 1, 2, "claude-code", nativelane.GitOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			text := chatText(cfg, currentShell(noCLI), path)
			if !strings.HasPrefix(text, "The Looptender loop for this chat is ") || !strings.Contains(text, filepath.Base(path)) {
				t.Errorf("the text does not name the configuration: %s", text)
			}
			for what, shown := range map[string]bool{" lanes spawn -c ": c.wantLanes, " lanes wait -c ": c.wantLanes, "--route is lane-docs": c.wantLanes, sessionpipe.ListenWords: c.wait} {
				if strings.Contains(text, what) != shown {
					t.Errorf("%q shown: %v, want %v:\n%s", what, !shown, shown, text)
				}
			}
			if !c.wantLanes && strings.Contains(strings.ToLower(text), " lane") {
				t.Errorf("lanes are off and the text speaks of them:\n%s", text)
			}
		})
	}
}

func TestInitEndsWithTheTextForTheChat(t *testing.T) {
	wake := []string{"--wake-when-idle", "--task", "Fictional text", "--max-sends", "3"}
	for name, c := range map[string]struct {
		vars         map[string]string
		input        string
		args         []string
		wait, enable bool
	}{
		"at a terminal":        {args: []string{"--session", "claude-code:" + chatID, "--non-interactive"}, enable: true},
		"with wakes":           {args: append([]string{"--session", "claude-code:" + chatID}, wake...), input: "\n\nyes\n", wait: true, enable: true},
		"inside the chat":      {vars: map[string]string{"CLAUDE_CODE_SESSION_ID": chatID}, enable: true},
		"inside a Codex chat":  {vars: map[string]string{"CODEX_SESSION_ID": chatCodexID}},
		"a Codex chat's setup": {args: []string{"--session", "codex:" + chatCodexID, "--non-interactive"}},
	} {
		t.Run(name, func(t *testing.T) {
			asPersonOutsideBB(t)
			for k, v := range c.vars {
				t.Setenv(k, v)
			}
			if c.wait {
				onTerminal(t, true)
			}
			code, dir, out, errOut := runObservedInit(t, c.input, noCLI, c.args...)
			if code != exitOK {
				t.Fatalf("exit %d: %s\n%s", code, errOut, out)
			}
			before, text, ok := strings.Cut(out, "\n  The Looptender loop for this chat is ")
			if !ok || !strings.Contains(text, filepath.Base(dir)) || strings.Contains(strings.ToLower(text), " lane") || strings.Contains(text, sessionpipe.ListenWords) != c.wait {
				t.Errorf("the last text is not true for this loop:\n%s", out)
			}
			if got := strings.Contains(before, "Turning them on is your step") && strings.Contains(before, " lanes enable -c "); got != c.enable {
				t.Errorf("lanes enable named as the person's step: %v, want %v\n%s", got, c.enable, out)
			}
		})
	}
	asPersonOutsideBB(t)
	code, _, out, errOut := runObservedInit(t, "", noCLI, "--session", "claude-code:"+chatID, "--non-interactive", "--json")
	var r initSessionpipeReport
	if code != exitOK || json.Unmarshal([]byte(out), &r) != nil || !strings.HasPrefix(r.ChatText, "The Looptender loop for this chat is ") {
		t.Errorf("json: exit %d %q %s", code, r.ChatText, errOut)
	}
}

func TestContextSaysWhatLooptenderDoesWithItsLanes(t *testing.T) {
	const old = "looptender does not message or create them"
	o := newObservedLoops(t)
	cfg := filepath.Join(o.dir, "example-chat.yaml")
	lanes := fmt.Sprintf("  progress: {repositories: [%s]}\n  lane_routes:\n    - id: lane-docs\n      adapter: claude\n      claude: {workdir: %s, cli: /example/claude}\n", o.dir, o.dir)
	write(t, cfg, o.body("example-chat", "claude-code:"+observedOwnSession, lanes), 0o600)
	o.cli(exitOK, "enable", "-c", cfg)
	t.Setenv("CLAUDE_CODE_SESSION_ID", observedOwnSession)
	says := func(name string, on bool) {
		t.Helper()
		_, _, text, _ := o.here()
		if strings.Contains(text, old) == on || strings.Contains(text, "starts one only when this session or a person asks") != on || strings.Contains(text, " lanes spawn -c ") != on {
			t.Errorf("%s:\n%s", name, text)
		}
	}
	says("before lanes are enabled", false)
	stateDir := filepath.Join(o.dir, "example-chat-state")
	if err := nativelane.EnableWith(stateDir, 1, 2, "claude-code", nativelane.GitOptions{}); err != nil {
		t.Fatal(err)
	}
	says("lanes on", true)
	if err := nativelane.Disable(stateDir); err != nil {
		t.Fatal(err)
	}
	says("lanes off again", false)
	record, err := filepath.Glob(filepath.Join(nativelane.Dir(stateDir), "*.json"))
	if err != nil || len(record) != 1 {
		t.Fatalf("the lanes record: %v %v", record, err)
	}
	write(t, record[0], "{not json", 0o600)
	says("an unreadable record", false)
}
