package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/workcheckpoint"
	"github.com/looptender/looptender/internal/worklog"
)

type successorAskReply struct {
	Preview *struct {
		Form                 string `json:"form"`
		StrongerRoute        bool   `json:"strongerRoute"`
		StrongerRouteWarning string `json:"strongerRouteWarning"`
	} `json:"preview"`
	Result    *studioWorkCheckpointResult   `json:"result"`
	Form      string                        `json:"form"`
	Challenge string                        `json:"challenge"`
	Options   *protocol.CredentialAssertion `json:"options"`
}

func decodeSuccessorAsk(t *testing.T, code int, raw []byte) successorAskReply {
	t.Helper()
	var reply successorAskReply
	if err := json.Unmarshal(raw, &reply); err != nil || code != http.StatusOK {
		t.Fatalf("reply: %d %v %s", code, err, raw)
	}
	studioValidateServed(t, "workCheckpointReply", raw)
	return reply
}

func validateSuccessorConfirm(t *testing.T, body map[string]any) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	studioValidateServed(t, "workCheckpointConfirmRequest", raw)
}

func newSuccessorAskEnv(t *testing.T, parentModel, parentEffort string) (*studioWorkTestEnv, string) {
	t.Helper()
	env := newStudioWorkTestEnv(t, parentModel, parentEffort, 2, 6)
	writeStudioLanes(t, env.entry.StateDir, []nativelane.Lane{{
		ID: "example-source", Loop: env.entry.Loop, Route: "claude-haiku-c", Adapter: "claude", Backend: nativelane.BackendHeadless,
		Repo: env.repo, Base: "origin/main", Branch: "lt/example-source", Worktree: filepath.Join(nativelane.LaneDir(env.entry.StateDir, "example-source"), "worktree"),
		SpawnedAt: env.now.Add(-15 * time.Minute), State: nativelane.Settled,
	}})
	return env, "api/v2/work/" + env.parentKey + "/lanes/example-source/checkpoint/"
}

func (e *studioWorkTestEnv) prepareSuccessor(base, route string, spawn bool) successorAskReply {
	e.t.Helper()
	w := e.post(base+"prepare", map[string]any{"route": route, "spawnSuccessor": spawn}, e.formToken(), e.session)
	reply := decodeSuccessorAsk(e.t, w.Code, w.Body.Bytes())
	if reply.Preview == nil {
		e.t.Fatalf("prepare gave no preview: %s", w.Body.String())
	}
	return reply
}

func (e *studioWorkTestEnv) confirmSuccessor(base string, body map[string]any) studioWorkCheckpointResult {
	e.t.Helper()
	validateSuccessorConfirm(e.t, body)
	w := e.post(base+"confirm", body, e.formToken(), e.session)
	reply := decodeSuccessorAsk(e.t, w.Code, w.Body.Bytes())
	if reply.Result == nil {
		e.t.Fatalf("confirm gave no result: %s", w.Body.String())
	}
	return *reply.Result
}

func rewriteStudioWorkFile(t *testing.T, path, old, replacement string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), old) {
		t.Fatalf("%q is not in %s", old, raw)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(raw), old, replacement, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
}

func requireNoCheckpoint(t *testing.T, stateDir, lane string) {
	t.Helper()
	store := workcheckpoint.NewStore(nativelane.LaneDir(stateDir, lane), time.Now)
	if records, err := store.ReadAll(); err != nil || len(records) != 0 {
		t.Fatalf("a refused handoff wrote a checkpoint: %v %+v", err, records)
	}
}

func TestStudioWorkCheckpointSuccessorOnAStrongerRouteAsks(t *testing.T) {
	for _, tc := range []struct {
		name, model, parent, effort, warning string
	}{
		{"stronger_model", "claude-fable-5-2", "claude-opus-5-6", "high", "stronger model"},
		{"higher_effort", "claude-opus-5-6", "claude-opus-5-6", "medium", "higher effort"},
		{"unrecognised_model", "claude-example-9", "claude-opus-5-6", "high", "does not recognise claude-example-9"},
		{"unnamed_parent_model", "claude-haiku-5-5", "", "high", "because the parent loop names no model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, base := newSuccessorAskEnv(t, tc.parent, tc.effort)
			rewriteStudioWorkFile(t, env.routesPath, "model: claude-opus-5-5", "model: "+tc.model)
			prep := env.prepareSuccessor(base, "claude-opus-b", true)
			if !prep.Preview.StrongerRoute || !strings.Contains(prep.Preview.StrongerRouteWarning, tc.warning) {
				t.Errorf("review does not ask: %+v", prep.Preview)
			}
			res := env.confirmSuccessor(base, map[string]any{"form": prep.Form})
			if res.Outcome != "refused" || !res.Retry || env.startCalls != 0 {
				t.Fatalf("unconfirmed successor: %+v with %d starts", res, env.startCalls)
			}
			requireNoCheckpoint(t, env.entry.StateDir, "example-source")
			if replay := env.confirmSuccessor(base, map[string]any{"form": prep.Form, "confirmStrongerRoute": true}); replay.Outcome != "review_again" || env.startCalls != 0 {
				t.Fatalf("a refused review was reused: %+v", replay)
			}
			prep = env.prepareSuccessor(base, "claude-opus-b", true)
			res = env.confirmSuccessor(base, map[string]any{"form": prep.Form, "confirmStrongerRoute": true})
			if res.Outcome != "done" || res.SuccessorLane == nil || env.startCalls != 1 {
				t.Fatalf("confirmed successor: %+v with %d starts", res, env.startCalls)
			}
		})
	}
}

func TestStudioWorkCheckpointDoesNotAskWithoutAStrongerSuccessor(t *testing.T) {
	for _, tc := range []struct {
		name, parent, route string
		spawn               bool
		starts              int
	}{
		{"weaker_successor", "claude-opus-5-6", "claude-sonnet-a", true, 1},
		{"successor_on_the_loop_route", "claude-opus-5-6", "primary", true, 1},
		{"successor_on_the_unnamed_loop_route", "", "primary", true, 1},
		{"stronger_than_the_source_lane_only", "claude-opus-5-6", "claude-opus-b", true, 1},
		{"no_successor", "claude-haiku-5-5", "claude-opus-b", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, base := newSuccessorAskEnv(t, tc.parent, "high")
			prep := env.prepareSuccessor(base, tc.route, tc.spawn)
			if prep.Preview.StrongerRoute || prep.Preview.StrongerRouteWarning != "" {
				t.Fatalf("unexpected question: %+v", prep.Preview)
			}
			if res := env.confirmSuccessor(base, map[string]any{"form": prep.Form}); res.Outcome != "done" || env.startCalls != tc.starts {
				t.Fatalf("confirm: %+v with %d starts", res, env.startCalls)
			}
		})
	}
}

func TestStudioWorkCheckpointSuccessorRechecksTheParentRoute(t *testing.T) {
	env, base := newSuccessorAskEnv(t, "claude-opus-5-6", "high")
	prep := env.prepareSuccessor(base, "claude-opus-b", true)
	rewriteStudioWorkFile(t, env.entry.ConfigPath, "claude-opus-5-6", "claude-haiku-5-5")
	res := env.confirmSuccessor(base, map[string]any{"form": prep.Form})
	if res.Outcome != "review_again" || env.startCalls != 0 {
		t.Fatalf("a weaker parent since the review: %+v with %d starts", res, env.startCalls)
	}
	requireNoCheckpoint(t, env.entry.StateDir, "example-source")
	if prep = env.prepareSuccessor(base, "claude-opus-b", true); !prep.Preview.StrongerRoute {
		t.Fatalf("the new review does not ask: %+v", prep.Preview)
	}
}

func TestRemoteWorkCheckpointSuccessorOnAStrongerRouteAsks(t *testing.T) {
	h, key, laneID, stateDir, _ := setupRemoteWorkHarness(t)
	oldDeps, oldAdmitted := lanesNativeDeps, lanesAdmitted
	t.Cleanup(func() { lanesNativeDeps, lanesAdmitted = oldDeps, oldAdmitted })
	starts := 0
	lanesNativeDeps = nativelane.Deps{
		Now: time.Now,
		Git: func(context.Context, string, ...string) error { return nil },
		Start: func(context.Context, config.Agent, string, string) error {
			starts++
			return nil
		},
	}
	lanesAdmitted = func() (bool, string) { return true, "" }
	routesPath, err := config.StandardRoutesPath()
	if err != nil {
		t.Fatal(err)
	}
	dockWrite(t, routesPath, "version: 1\nroutes:\n  - {id: claude-fable-a, provider: claude-code, model: claude-fable-5-2, effort: medium, group: example-limit, enter: headless}\n")
	store := worklog.NewStore(nativelane.LaneDir(stateDir, laneID), time.Now)
	for _, event := range []worklog.Event{
		{Provider: "acp", Kind: worklog.KindPermissionResolved, RequestID: "perm-remote-1", Decision: worklog.DecisionDeny},
		{Provider: "acp", Kind: worklog.KindTurnEnded, StopReason: "end_turn"},
	} {
		if _, err := store.Append(event); err != nil {
			t.Fatal(err)
		}
	}
	base := "/api/v2/work/" + key + "/lanes/" + laneID + "/checkpoint/"
	for _, confirmed := range []bool{false, true} {
		w := h.do(http.MethodPost, base+"prepare", map[string]any{"route": "claude-fable-a", "spawnSuccessor": true}, nil)
		prep := decodeSuccessorAsk(t, w.Code, w.Body.Bytes())
		if prep.Preview == nil || !prep.Preview.StrongerRoute || !strings.Contains(prep.Preview.StrongerRouteWarning, "stronger model") {
			t.Errorf("remote review does not ask: %s", w.Body.String())
		}
		body := map[string]any{"form": prep.Form, "challenge": prep.Challenge, "credential": json.RawMessage(h.key.Get(prep.Options))}
		if confirmed {
			body["confirmStrongerRoute"] = true
		}
		validateSuccessorConfirm(t, body)
		w = h.do(http.MethodPost, base+"confirm", body, nil)
		reply := decodeSuccessorAsk(t, w.Code, w.Body.Bytes())
		want, wantStarts := "refused", 0
		if confirmed {
			want, wantStarts = "done", 1
		}
		if reply.Result == nil || reply.Result.Outcome != want || starts != wantStarts {
			t.Fatalf("confirmed=%v: %s with %d starts", confirmed, w.Body.String(), starts)
		}
		if !confirmed {
			requireNoCheckpoint(t, stateDir, laneID)
		}
	}
}
