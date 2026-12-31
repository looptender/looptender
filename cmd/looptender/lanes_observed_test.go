package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
)

func TestObservedCallerOf(t *testing.T) {
	const own = "00000000-0000-4000-8000-0000000000aa"
	for name, tc := range map[string]struct {
		observed            bool
		harness, id, envVar string
		want                observedCaller
	}{
		"a loop that is not observed ignores the variable": {false, "", "", own, observedCallerNotObserved},
		"no session variable is a person's terminal":       {true, claudeCodeHarness, own, "", observedCallerPerson},
		"the same Claude Code session":                     {true, claudeCodeHarness, own, own, observedCallerOwnSession},
		"another Claude Code session":                      {true, claudeCodeHarness, own, "00000000-0000-4000-8000-0000000000bb", observedCallerOtherSession},
		"a prefix of the session ID":                       {true, claudeCodeHarness, own, own[:8], observedCallerOtherSession},
		"an observed Codex session with a matching ID":     {true, "codex", own, own, observedCallerOtherSession},
		"an unreadable session reference":                  {true, "", "", own, observedCallerOtherSession},
	} {
		if got := observedCallerOf(tc.observed, tc.harness, tc.id, tc.envVar); got != tc.want {
			t.Errorf("%s: %d, want %d", name, got, tc.want)
		}
	}
}

func TestLanesSpawnControlDecisionForEachCaller(t *testing.T) {
	const starts, startsWithNote, refuses = "starts", "starts with a note", "refuses"
	const cfg = "/example/observed.yaml"
	for name, tc := range map[string]struct {
		gate          decide.Control
		loadErr       error
		agent, person string
	}{
		"enabled":              {decide.Control{Enabled: true}, nil, starts, starts},
		"stopped":              {decide.Control{Enabled: true, Stop: true}, nil, refuses, refuses},
		"stopped and paused":   {decide.Control{Enabled: true, Stop: true, Paused: true}, nil, refuses, refuses},
		"stopped and disabled": {decide.Control{Stop: true}, nil, refuses, refuses},
		"paused":               {decide.Control{Enabled: true, Paused: true}, nil, refuses, startsWithNote},
		"awaiting a person":    {decide.Control{Enabled: true, AwaitingUser: true}, nil, refuses, startsWithNote},
		"completed":            {decide.Control{Enabled: true, Completed: true}, nil, refuses, startsWithNote},
		"not enabled":          {decide.Control{}, nil, refuses, startsWithNote},
		"unreadable":           {decide.Control{Enabled: true}, errors.New("fictional read failure"), refuses, refuses},
	} {
		for caller, want := range map[bool]string{true: tc.agent, false: tc.person} {
			note, err := lanesSpawnControlDecision(caller, tc.gate, name, tc.loadErr, cfg)
			got := starts
			switch {
			case err != nil:
				got = refuses
			case note != "":
				got = startsWithNote
			}
			if got != want {
				t.Errorf("%s, agent %v: %s (%q, %v), want %s", name, caller, got, note, err, want)
			}
			if got == startsWithNote && !strings.Contains(note, name) {
				t.Errorf("%s: the note does not name the state: %q", name, note)
			}
			if got == refuses && !caller && tc.loadErr == nil && !strings.Contains(err.Error(), "looptender resume -c "+cfg) {
				t.Errorf("%s: a person's refusal does not name the resume command: %v", name, err)
			}
		}
	}
}

func TestTheObservedReviewKeepsTheNetworkAndLocalServicesLines(t *testing.T) {
	claude := config.Agent{Adapter: "claude", Claude: &config.Claude{Workdir: "/example/app"}}
	codex := config.Agent{Adapter: "codex", Codex: &config.Codex{Workdir: "/example/app", Sandbox: nativelane.CodexLaneSandbox}}
	observed := config.Agent{Adapter: config.SessionpipeAdapter, Sessionpipe: &config.Sessionpipe{Session: "claude-code:example", EventsFile: "/example/events.jsonl"}}
	const services = "\n                  and may reach the local services of your user on this computer, including this account's\n                  stored logins and Looptender's own router\n"
	network := func(review string) string {
		var block []string
		for _, line := range strings.Split(review, "\n") {
			switch {
			case strings.HasPrefix(line, "  Network "):
				block = append(block, line)
			case len(block) > 0 && strings.HasPrefix(line, "                  "):
				block = append(block, line)
			case len(block) > 0:
				return strings.Join(block, "\n") + "\n"
			}
		}
		return ""
	}
	for name, tc := range map[string]struct {
		provider string
		route    config.Agent
		git      nativelane.GitOptions
		services bool
	}{
		"Claude Code lanes":                  {"claude-code", claude, nativelane.GitOptions{}, true},
		"Codex lanes":                        {"codex", codex, nativelane.GitOptions{}, true},
		"Codex lane Git with network":        {"codex", codex, nativelane.GitOptions{On: true, Network: true}, true},
		"Codex lane Git without any network": {"codex", codex, nativelane.GitOptions{On: true}, false},
	} {
		render := func(agent config.Agent, laneOnly bool) string {
			cfg := &config.Config{Loop: config.Loop{Name: "example", StateDir: "/example/state", Agent: agent}}
			var out bytes.Buffer
			lanesWriteReview(&out, cfg, tc.provider, false, []lanesReviewRoute{{id: "lane-docs", agent: tc.route, laneOnly: laneOnly}}, 1, 4, tc.git)
			return out.String()
		}
		ordinary, seen := render(tc.route, false), render(observed, true)
		if !strings.Contains(seen, "  Own session ") || strings.Contains(ordinary, "  Own session ") {
			t.Fatalf("%s: the reviews are not an observed and an ordinary one:\n%s\n%s", name, seen, ordinary)
		}
		if got, want := network(seen), network(ordinary); got == "" || got != want {
			t.Errorf("%s: the observed review says\n%s\nthe ordinary one\n%s", name, got, want)
		}
		if got := strings.Contains(network(seen), services); got != tc.services {
			t.Errorf("%s: local services line shown %v, want %v:\n%s", name, got, tc.services, seen)
		}
	}
}

func TestLanesWaitDecide(t *testing.T) {
	lane := func(id, state string) nativelane.Lane { return nativelane.Lane{ID: id, State: state} }
	for name, tc := range map[string]struct {
		facts lanesWaitFacts
		want  lanesWaitVerdict
		ended string
		id    string
	}{
		"a lane still running":           {lanesWaitFacts{Lanes: []nativelane.Lane{lane("docs", nativelane.Running)}}, lanesWaitContinue, "", ""},
		"a lane settled since the start": {lanesWaitFacts{Lanes: []nativelane.Lane{lane("docs", nativelane.Settled), lane("tests", nativelane.Running)}}, lanesWaitFinished, "docs", ""},
		"lanes that ended before the start are not repeated": {lanesWaitFacts{Lanes: []nativelane.Lane{lane("docs", nativelane.Settled), lane("tests", nativelane.Running)},
			EndedAt: map[string]bool{"docs": true}}, lanesWaitContinue, "", ""},
		"an error and a missing handoff both end the wait":             {lanesWaitFacts{Lanes: []nativelane.Lane{lane("b", nativelane.Errored), lane("a", nativelane.NoHandoff)}}, lanesWaitFinished, "a,b", ""},
		"nothing running or requested":                                 {lanesWaitFacts{Lanes: []nativelane.Lane{lane("docs", nativelane.Settled)}, EndedAt: map[string]bool{"docs": true}}, lanesWaitNothing, "", ""},
		"a requested lane is waited for":                               {lanesWaitFacts{Requested: map[string]bool{"docs": true}}, lanesWaitContinue, "", ""},
		"a stopped loop ends the wait":                                 {lanesWaitFacts{Lanes: []nativelane.Lane{lane("docs", nativelane.Running)}, Stopped: true}, lanesWaitStopped, "", ""},
		"a lane that settled is printed even when the loop is stopped": {lanesWaitFacts{Lanes: []nativelane.Lane{lane("docs", nativelane.Settled)}, Stopped: true}, lanesWaitFinished, "docs", ""},
		"a named lane that already ended":                              {lanesWaitFacts{Lanes: []nativelane.Lane{lane("docs", nativelane.Settled)}, Named: []string{"docs"}, EndedAt: map[string]bool{"docs": true}}, lanesWaitFinished, "docs", ""},
		"a named lane still running, another ended":                    {lanesWaitFacts{Lanes: []nativelane.Lane{lane("docs", nativelane.Running), lane("tests", nativelane.Settled)}, Named: []string{"docs"}}, lanesWaitContinue, "", ""},
		"a named lane that is only requested":                          {lanesWaitFacts{Named: []string{"docs"}, Requested: map[string]bool{"docs": true}}, lanesWaitContinue, "", ""},
		"a named lane nobody recorded":                                 {lanesWaitFacts{Lanes: []nativelane.Lane{lane("docs", nativelane.Running)}, Named: []string{"absent"}}, lanesWaitNoSuchLane, "", "absent"},
		"a named lane whose start is unknown":                          {lanesWaitFacts{Lanes: []nativelane.Lane{lane("docs", nativelane.Unknown)}, Named: []string{"docs"}}, lanesWaitFinished, "docs", ""},
	} {
		verdict, ended, id := lanesWaitDecide(tc.facts)
		var ids []string
		for _, l := range ended {
			ids = append(ids, l.ID)
		}
		if verdict != tc.want || strings.Join(ids, ",") != tc.ended || id != tc.id {
			t.Errorf("%s: verdict %d ended %v id %q, want %d %q %q", name, verdict, ids, id, tc.want, tc.ended, tc.id)
		}
	}
}
