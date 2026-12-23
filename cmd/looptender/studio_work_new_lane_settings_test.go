package main

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func (e *studioWorkTestEnv) newLaneReply(path string, body any, form string) studioWorkNewReply {
	e.t.Helper()
	w := e.post(path, body, form, e.session)
	var reply studioWorkNewReply
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil || w.Code != http.StatusOK {
		e.t.Fatalf("%s: %d %v %s", path, w.Code, err, w.Body.String())
	}
	return reply
}

func (e *studioWorkTestEnv) prepareNewLane(route string) studioWorkNewReply {
	e.t.Helper()
	return e.newLaneReply(studioWorkNewPrepare, studioWorkNewPrepareRequest{
		Parent: e.parentKey, ID: "example-new", Repo: e.repo, Base: "origin/main", Branch: "lane/example-new", Brief: "Write fictional docs.", Route: route,
	}, e.formToken())
}

func (e *studioWorkTestEnv) confirmNewLane(prepared studioWorkNewReply) studioWorkNewResult {
	e.t.Helper()
	reply := e.newLaneReply(studioWorkNewConfirm, map[string]any{"action": studioWorkNewAction, "confirmStrongerRoute": true}, prepared.Preview.Form)
	if reply.Result == nil {
		e.t.Fatalf("confirm gave no result: %+v", reply)
	}
	return *reply.Result
}

func (e *studioWorkTestEnv) codexFirstRoute() {
	e.t.Helper()
	raw, err := os.ReadFile(e.entry.ConfigPath)
	if err != nil {
		e.t.Fatal(err)
	}
	head, rest, _ := strings.Cut(string(raw), "  claude:\n")
	_, tail, _ := strings.Cut(rest, "  fallbacks:")
	head = strings.Replace(strings.Replace(head, "adapter: claude", "adapter: codex", 1), "provider: claude-code", "provider: codex", 1)
	repo, _ := json.Marshal(e.repo)
	text := head + "  codex: {workdir: " + string(repo) + ", model: example-model, sandbox: workspace-write}\n  fallbacks:" + tail
	if err := os.WriteFile(e.entry.ConfigPath, []byte(text), 0o600); err != nil {
		e.t.Fatal(err)
	}
	if _, err := config.Load(e.entry.ConfigPath); err != nil {
		e.t.Fatal(err)
	}
}

func TestNewLaneReviewFollowsTheLoopsLaneSettings(t *testing.T) {
	for _, tc := range []struct {
		name, provider, route, runs, refused string
		codexFirst                           bool
	}{
		{"default on Claude Code lanes", "claude-code", "", "std-claude", "", false},
		{"default passes over the standard list to a Codex first route", "codex", "", "primary", "", true},
		{"no default route the lanes can run on", "codex", "", "", "Neither the standard route list nor this loop's first route can run a lane here. The first route runs on Claude Code, but this loop's lanes run on Codex. Choose another route, or change the lane provider from a terminal with `looptender lanes enable --provider claude-code`. Nothing was started.", false},
		{"loop route on the lane provider", "codex", "own-codex", "own-codex", "", false},
		{"loop route on another provider", "claude-code", "own-codex", "", "This route runs on Codex, but this loop's lanes run on Claude Code. Choose another route, or change the lane provider from a terminal with `looptender lanes enable --provider codex`. Nothing was started.", false},
		{"standard route on another provider", "codex", "std-claude", "", "This route runs on Claude Code, but this loop's lanes run on Codex.", false},
		{"metered loop route", "claude-code", "own-metered", "", "This route is billed per use", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, _ := newStartsLaneEnv(t)
			if tc.codexFirst {
				env.codexFirstRoute()
			}
			env.enableLanes(tc.provider, false)
			reply := env.prepareNewLane(tc.route)
			if tc.refused != "" {
				if reply.Preview != nil || reply.Result == nil || reply.Result.Outcome != "refused" || reply.Result.Field != "route" || !strings.Contains(reply.Result.Text, tc.refused) {
					t.Fatalf("want a refusal saying %q: %+v %+v", tc.refused, reply.Preview, reply.Result)
				}
				return
			}
			if reply.Preview == nil {
				t.Fatalf("refused: %+v", reply.Result)
			}
			raw, err := json.Marshal(reply.Preview)
			if err != nil {
				t.Fatal(err)
			}
			if wantCodex := tc.provider == "codex"; strings.Contains(string(raw), "headless Codex lane") != wantCodex {
				t.Errorf("the review names the wrong agent: %s", raw)
			}
			result := env.confirmNewLane(reply)
			if result.Outcome != "done" || result.Lane == nil || !strings.Contains(result.Text, "on route "+tc.runs+" ") || env.startCalls != 1 {
				t.Errorf("want a lane on %s: %+v with %d starts", tc.runs, result, env.startCalls)
			}
		})
	}
}

func TestNewLaneConfirmRechecksTheLaneSettings(t *testing.T) {
	env, _ := newStartsLaneEnv(t)
	prepared := env.prepareNewLane("own-claude")
	if prepared.Preview == nil {
		t.Fatalf("refused: %+v", prepared.Result)
	}
	env.enableLanes("codex", false)
	result := env.confirmNewLane(prepared)
	if result.Outcome != "review_again" || !strings.Contains(result.Text, "lane settings") || env.startCalls != 0 {
		t.Errorf("changed settings: %+v with %d starts", result, env.startCalls)
	}
}
