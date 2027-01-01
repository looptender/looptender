package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

const (
	chatID      = "0bbbbbbb-1111-4222-8333-555555555555"
	chatCodexID = "0199aaaa-2222-7333-8444-666666666666"
)

func asPersonOutsideBB(t *testing.T) {
	t.Helper()
	for _, name := range append([]string{"BB_THREAD_ID", "LOOPTENDER_SUPERVISED_LOOP", "KEEPGOING_SUPERVISED_LOOP"}, chatShellVars...) {
		t.Setenv(name, "")
	}
}

func chatTerminal(t *testing.T, terminal bool) {
	t.Helper()
	old := chatInputIsTerminal
	chatInputIsTerminal = func(io.Reader) bool { return terminal }
	t.Cleanup(func() { chatInputIsTerminal = old })
}

func runObservedInit(t *testing.T, input string, lookPath func(string) (string, error), args ...string) (code int, dir, stdout, stderr string) {
	t.Helper()
	var answers []io.Reader
	for line := range strings.SplitAfterSeq(input, "\n") {
		answers = append(answers, strings.NewReader(line))
	}
	return runObservedReader(t, io.MultiReader(answers...), lookPath, args...)
}
func runObservedReader(t *testing.T, input io.Reader, lookPath func(string) (string, error), args ...string) (code int, dir, stdout, stderr string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "setup")
	var out, errOut bytes.Buffer
	e := env{ctx: context.Background(), stdout: &out, stderr: &errOut}
	code = setupLoop(e, append([]string{"--agent", "sessionpipe", "--directory", dir}, args...), input, lookPath)
	return code, dir, out.String(), errOut.String()
}

func writtenSession(t *testing.T, dir string) string {
	t.Helper()
	cfg, err := config.Load(filepath.Join(dir, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Loop.Agent.Sessionpipe.Session
}

func TestInitInAChatShellReadsItsSession(t *testing.T) {
	for name, c := range map[string]struct {
		variable, id, want, program string
	}{
		"Claude Code": {"CLAUDE_CODE_SESSION_ID", chatID, "claude-code:" + chatID, "Claude Code"},
		"Codex":       {"CODEX_SESSION_ID", chatCodexID, "codex:" + chatCodexID, "Codex"},
	} {
		t.Run(name, func(t *testing.T) {
			asPersonOutsideBB(t)
			t.Setenv(c.variable, c.id)
			if c.program == "Codex" {
				t.Setenv("CODEX_THREAD_ID", "0199bbbb-2222-7333-8444-777777777777")
			}
			origin := c.variable + ", which " + c.program + " sets in this shell"
			for _, args := range [][]string{nil, {"--non-interactive"}} {
				code, dir, out, errOut := runObservedInit(t, "", noCLI, args...)
				if code != exitOK {
					t.Fatalf("%v: exit %d: %s\n%s", args, code, errOut, out)
				}
				if got := writtenSession(t, dir); got != c.want {
					t.Errorf("%v: session %q, want %q", args, got, c.want)
				}
				if !strings.Contains(out, origin) {
					t.Errorf("%v: the output does not say where the session came from:\n%s", args, out)
				}
			}
			code, _, out, errOut := runObservedInit(t, "", noCLI, "--non-interactive", "--json")
			var r initSessionpipeReport
			if code != exitOK || json.Unmarshal([]byte(out), &r) != nil || r.Session != c.want || r.SessionFrom != c.variable {
				t.Errorf("json: exit %d, %+v: %s", code, r, errOut)
			}
		})
	}
}

func TestInitInAChatShellOffersItsSessionAsTheDefault(t *testing.T) {
	asPersonOutsideBB(t)
	chatTerminal(t, true)
	t.Setenv("CLAUDE_CODE_SESSION_ID", chatID)
	code, dir, out, errOut := runObservedInit(t, "\n\n\n", noCLI)
	if code != exitOK || writtenSession(t, dir) != "claude-code:"+chatID {
		t.Fatalf("exit %d: %s\n%s", code, errOut, out)
	}
	if !strings.Contains(out, "[claude-code:"+chatID+"]: ") {
		t.Errorf("the session is not shown as the default:\n%s", out)
	}
	code, dir, out, errOut = runObservedInit(t, spSession+"\n\n\n", noCLI)
	if code != exitOK || writtenSession(t, dir) != spSession {
		t.Errorf("a typed session did not win: exit %d: %s\n%s", code, errOut, out)
	}
	code, dir, _, errOut = runObservedInit(t, "", noCLI, "--session", spSession, "--non-interactive")
	if code != exitOK || writtenSession(t, dir) != spSession {
		t.Errorf("--session did not win: exit %d: %s", code, errOut)
	}
	if code, dir, _, _ = runObservedInit(t, "", noCLI); code == exitOK {
		t.Error("a person who ended the input at a terminal got a setup")
	} else if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("an ended setup left a directory")
	}
}

func TestInitNeverGuessesTheChatSession(t *testing.T) {
	type vars map[string]string
	for name, c := range map[string]struct {
		vars vars
		want string
	}{
		"two sessions":            {vars{"CLAUDE_CODE_SESSION_ID": chatID, "CODEX_SESSION_ID": chatCodexID}, "names two sessions, in CLAUDE_CODE_SESSION_ID and CODEX_SESSION_ID"},
		"not an id":               {vars{"CLAUDE_CODE_SESSION_ID": "a title with spaces"}, "CLAUDE_CODE_SESSION_ID does not hold a session id"},
		"only a Codex thread":     {vars{"CODEX_THREAD_ID": chatCodexID}, "needs --session"},
		"a BB thread":             {vars{"CLAUDE_CODE_SESSION_ID": chatID, "BB_THREAD_ID": "thr_example"}, "needs --session"},
		"a supervised session":    {vars{"CLAUDE_CODE_SESSION_ID": chatID, "LOOPTENDER_SUPERVISED_LOOP": "/example/state"}, "needs --session"},
		"an older build's marker": {vars{"CODEX_SESSION_ID": chatCodexID, "KEEPGOING_SUPERVISED_LOOP": "/example/state"}, "needs --session"},
	} {
		t.Run(name, func(t *testing.T) {
			asPersonOutsideBB(t)
			for k, v := range c.vars {
				t.Setenv(k, v)
			}
			code, dir, out, errOut := runObservedInit(t, "", noCLI, "--non-interactive")
			if code != exitUsage || !strings.Contains(errOut, c.want) {
				t.Errorf("exit %d, want the refusal to say %q: %s\n%s", code, c.want, errOut, out)
			}
			for _, id := range []string{chatID, chatCodexID, "a title with spaces"} {
				if strings.Contains(out+errOut, id) {
					t.Errorf("the output proposes %q:\n%s%s", id, out, errOut)
				}
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Error("a refused setup left a directory")
			}
		})
	}
}

func TestInitInABBThreadKeepsItsSteps(t *testing.T) {
	asPersonOutsideBB(t)
	t.Setenv("CLAUDE_CODE_SESSION_ID", chatID)
	t.Setenv("BB_THREAD_ID", "thr_example")
	code, _, out, errOut := runObservedInit(t, "", noCLI, "--non-interactive", "--session", spSession)
	if code != exitOK || !strings.Contains(out, "Three steps to try it") || strings.Contains(out, "inside a chat") {
		t.Errorf("exit %d: %s\n%s", code, errOut, out)
	}
}

func TestInitInAChatShellSplitsTheNextSteps(t *testing.T) {
	asPersonOutsideBB(t)
	t.Setenv("CLAUDE_CODE_SESSION_ID", chatID)
	code, _, out, errOut := runObservedInit(t, "", noCLI)
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	_, rest, ok := strings.Cut(out, "For you, in a terminal of your own")
	person, agent, ok2 := strings.Cut(rest, "For the chat's agent")
	if !ok || !ok2 {
		t.Fatalf("the steps are not split:\n%s", out)
	}
	personOnly := []string{sinkManual, sinkList, "sessionpipe sink add "}
	if runtime.GOOS == "windows" {
		personOnly = append(personOnly, " start --background -c ")
	} else {
		personOnly = append(personOnly, " enable -c ", " service install -c ")
	}
	for _, want := range personOnly {
		if !strings.Contains(person, want) || strings.Contains(agent, want) {
			t.Errorf("%q is not the person's step alone:\n%s", want, out)
		}
	}
	for _, want := range []string{" doctor -c ", " status -c "} {
		if !strings.Contains(agent, want) || strings.Contains(person, want) {
			t.Errorf("%q is not the agent's step alone:\n%s", want, out)
		}
	}
	for _, want := range []string{"every agent session on this computer", "title, folder, repository, branch, model, link and account id", "never wakes the chat"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestInitInAChatShellNeverTurnsWakesOn(t *testing.T) {
	wake := []string{"--wake-when-idle", "--task", "Fictional text", "--max-sends", "3", "--name", "x", "--events-file", "/example/events.jsonl"}
	other := "claude-code:0ccccccc-1111-4222-8333-777777777777"
	for name, c := range map[string]struct {
		vars map[string]string
		args []string
		want string
	}{
		"its own session": {map[string]string{"CLAUDE_CODE_SESSION_ID": chatID}, nil, " --session " + commandQuote("claude-code:"+chatID) + " --wake-when-idle "},
		"a named session": {map[string]string{"CLAUDE_CODE_SESSION_ID": chatID}, []string{"--session", other}, " --session " + commandQuote(other) + " --wake-when-idle "},
		"two sessions":    {map[string]string{"CLAUDE_CODE_SESSION_ID": chatID, "CODEX_SESSION_ID": chatCodexID}, nil, " --session <harness>:<id> --wake-when-idle "},
		"a dry run":       {map[string]string{"CODEX_SESSION_ID": chatCodexID}, []string{"--dry-run"}, " --session " + commandQuote("codex:"+chatCodexID) + " --wake-when-idle "},
	} {
		t.Run(name, func(t *testing.T) {
			asPersonOutsideBB(t)
			chatTerminal(t, true)
			for k, v := range c.vars {
				t.Setenv(k, v)
			}
			code, dir, out, errOut := runObservedInit(t, "yes\nyes\nyes\n", noCLI, append(append([]string{}, wake...), c.args...)...)
			if code != exitUsage || !strings.Contains(errOut, "refused inside a chat") || !strings.Contains(errOut, c.want) || strings.Contains(out, "SEND") {
				t.Errorf("exit %d, want %q: %s\n%s", code, c.want, errOut, out)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Error("a refused setup left a directory")
			}
		})
	}
}
