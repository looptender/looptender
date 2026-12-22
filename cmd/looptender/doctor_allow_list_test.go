package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

const exampleLooptender = "/opt/example/bin/looptender"

func allowListCheck(t *testing.T, f *doctorFixture) *doctorCheck {
	t.Helper()
	before, err := os.ReadFile(f.config)
	if err != nil {
		t.Fatal(err)
	}
	_, r, _ := f.run(t, nil, "--offline")
	after, err := os.ReadFile(f.config)
	if err != nil || string(after) != string(before) {
		t.Fatalf("doctor changed the configuration: %v", err)
	}
	for i := range r.Checks {
		if r.Checks[i].ID == "agent.primary.allow_list" {
			return &r.Checks[i]
		}
	}
	return nil
}

func allowListFixture(t *testing.T, role, mode string, extra []string) *doctorFixture {
	t.Helper()
	f := newDoctorFixture(t)
	root, err := filepath.EvalSymlinks(f.root)
	if err != nil {
		t.Fatal(err)
	}
	f.state = filepath.Join(root, "state")
	f.loop["state_dir"] = f.state
	delete(f.loop, "bb")
	f.loop["adapter"], f.loop["provider"] = "claude", "claude-code"
	f.loop["claude"] = map[string]any{"cli": f.executable, "workdir": f.root, "permission_mode": mode, "extra_args": extra}
	f.loop["prompt"] = prompt.GeneratedPrompt("'"+exampleLooptender+"'", "'/opt/example/loop/looptender.yaml'", "Coordinate the fictional example task.")
	f.save(t)
	if role != "" {
		if err := os.MkdirAll(f.state, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := state.SaveLoopRole(f.state, state.LoopRole{Role: role}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func TestDoctorCoordinatorAllowList(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the rule form for a Windows path is reported as unchecked")
	}
	p := exampleLooptender
	for _, c := range []struct {
		name string
		mode string
		args []string
		want string
		text string
	}{
		{"the rule setup writes", "acceptEdits", []string{"--allowedTools", "Bash(git:*),Bash(" + p + ":*)"}, "ok", "complete, await-user, cortex recall"},
		{"the space form", "acceptEdits", []string{"--allowedTools", "Bash(" + p + " *)"}, "ok", ""},
		{"the hyphenated flag, joined", "acceptEdits", []string{"--allowed-tools=Bash(" + p + ":*)"}, "ok", ""},
		{"several values", "acceptEdits", []string{"--allowedTools", "Read", "Bash(" + p + ":*)", "--add-dir", "/opt/example/notes"}, "ok", ""},
		{"every Bash command", "acceptEdits", []string{"--allowedTools", "Bash"}, "ok", ""},
		{"one rule per command", "acceptEdits", []string{"--allowedTools", "Bash(" + p + " complete:*)", "Bash(" + p + " await-user:*)", "Bash(" + p + " cortex:*)"}, "ok", ""},
		{"a rule that quotes the path as the wake does", "acceptEdits", []string{"--allowedTools", "Bash('" + p + "' *)"}, "ok", ""},
		{"a rule that names the configuration unquoted", "acceptEdits", []string{"--allowedTools", "Bash(" + p + " * -c /opt/example/loop/looptender.yaml*)"}, "ok", ""},
		{"a mode that skips prompts", "bypassPermissions", nil, "ok", "does not consult"},
		{"the bare name only", "acceptEdits", []string{"--allowedTools", "Bash(looptender:*)"}, "warning", "complete, await-user, cortex recall"},
		{"no allow-list", "acceptEdits", nil, "warning", "does not cover"},
		{"another installation", "acceptEdits", []string{"--allowedTools", "Bash(/opt/other/looptender:*)"}, "warning", "does not cover"},
		{"one command missing", "acceptEdits", []string{"--allowedTools", "Bash(" + p + " complete:*),Bash(" + p + " cortex recall:*)"}, "warning", ": await-user."},
		{"a longer program name", "acceptEdits", []string{"--allowedTools", "Bash(" + p + "-old:*)"}, "warning", "does not cover"},
		{"a colon in the middle is literal", "acceptEdits", []string{"--allowedTools", "Bash(" + p + ":* complete)"}, "warning", "does not cover"},
		{"an unrelated quoted rule", "acceptEdits", []string{"--allowedTools", `Bash(git commit -m "example":*)`}, "warning", "does not cover"},
		{"a deny rule wins", "acceptEdits", []string{"--allowedTools", "Bash", "--disallowedTools", "Bash(" + p + " complete:*)"}, "warning", "refuses looptender commands its wake policy tells it to run: complete."},
		{"an escaped rule", "acceptEdits", []string{"--allowedTools", `Bash(/opt/example/bin/loop\tender:*)`}, "unavailable", "1 entry in --allowedTools has a form"},
		{"a rule with a home shorthand", "acceptEdits", []string{"--allowedTools", "Bash(~/bin/looptender:*)"}, "unavailable", "could not be checked"},
		{"an unclosed rule", "acceptEdits", []string{"--allowedTools", "Bash(" + p + ":*"}, "unavailable", "could not be checked"},
		{"a tool name pattern", "acceptEdits", []string{"--allowedTools", "B*"}, "unavailable", "could not be checked"},
		{"an unreadable deny rule", "acceptEdits", []string{"--allowedTools", "Bash", "--disallowedTools", "Bash($HOME/bin/looptender:*)"}, "unavailable", "--disallowedTools"},
		{"the auto mode", "auto", nil, "unavailable", "auto permission mode"},
		{"rules in a settings argument", "acceptEdits", []string{"--settings", "/opt/example/settings.json"}, "unavailable", "--settings"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := allowListCheck(t, allowListFixture(t, state.RoleCoordinator, c.mode, c.args))
			if got == nil || got.Status != c.want || !strings.Contains(got.Message, c.text) {
				t.Fatalf("got %+v, want %s with %q", got, c.want, c.text)
			}
			if got.Status == "warning" && !strings.Contains(got.Fix, "ooptender ") {
				t.Fatalf("no next step: %+v", got)
			}
			if got.Status == "unavailable" && got.Fix != "" {
				t.Fatalf("an unchecked allow-list suggests a change: %+v", got)
			}
		})
	}
}

func TestDoctorAllowListAppliesToCoordinatorsOnly(t *testing.T) {
	for _, role := range []string{"", state.RoleTask} {
		if got := allowListCheck(t, allowListFixture(t, role, "acceptEdits", nil)); got != nil {
			t.Fatalf("role %q was checked: %+v", role, got)
		}
	}
	f := allowListFixture(t, "", "acceptEdits", nil)
	if err := nativelane.Enable(f.state, 1, 2, "claude-code"); err != nil {
		t.Fatal(err)
	}
	if got := allowListCheck(t, f); got == nil {
		t.Fatal("a loop with native lanes on was not checked")
	}
}

func TestDoctorAllowListNeedsTheGeneratedWakePolicy(t *testing.T) {
	f := allowListFixture(t, state.RoleCoordinator, "acceptEdits", nil)
	f.loop["prompt"] = "Coordinate the fictional example task."
	f.save(t)
	if got := allowListCheck(t, f); got == nil || got.Status != "unavailable" {
		t.Fatalf("got %+v", got)
	}
}

func TestDoctorAllowListAcceptsWhatSetupWrites(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the rule form for a Windows path is reported as unchecked")
	}
	s := newSetupFixture(t)
	if code, _, errOut := s.run(t, coordinatorArgs(s, "claude"), ""); code != 0 {
		t.Fatalf("%d: %s", code, errOut)
	}
	f := &doctorFixture{root: s.root, config: filepath.Join(s.destination, "looptender.yaml")}
	if got := allowListCheck(t, f); got == nil || got.Status != "ok" {
		t.Fatalf("got %+v", got)
	}
}
