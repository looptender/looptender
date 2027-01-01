package main

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/nativelane"
)

func (e *studioWorkTestEnv) enableLanes(provider string, git bool) {
	e.t.Helper()
	if err := nativelane.EnableWith(e.entry.StateDir, 2, 6, provider, nativelane.GitOptions{On: git}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *studioWorkTestEnv) makeRepository() {
	e.t.Helper()
	if out, err := exec.Command("git", "init", "-q", e.repo).CombinedOutput(); err != nil {
		e.t.Fatalf("git init: %v %s", err, out)
	}
}

func (e *studioWorkTestEnv) loopStartsLane() map[string]*bool {
	e.t.Helper()
	loop := e.routesDocument().Loops[0]
	served := map[string]*bool{"primary": loop.First.StartsLane}
	for _, row := range loop.Routes {
		served[row.ID] = row.StartsLane
	}
	return served
}

func TestCheckpointReviewAndStartsLaneFollowTheLoopsLaneSettings(t *testing.T) {
	for _, tc := range []struct {
		name, provider string
		git            bool
		starts         map[string]bool
		standard       bool
	}{
		{"Claude Code lanes", "claude-code", false, map[string]bool{"primary": true, "own-claude": true, "own-codex": false, "own-codex-folder": false}, true},
		{"Codex lanes", "codex", false, map[string]bool{"primary": false, "own-claude": false, "own-codex": true, "own-codex-folder": false}, false},
		{"Codex lanes with Git", "codex", true, map[string]bool{"primary": false, "own-claude": false, "own-codex": runtime.GOOS != "windows", "own-codex-folder": false}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, base := newStartsLaneEnv(t)
			env.enableLanes(tc.provider, tc.git)
			served := env.loopStartsLane()
			for route, want := range tc.starts {
				if startsLaneText(served[route]) != fmt.Sprint(want) {
					t.Errorf("%s: startsLane %s, want %v", route, startsLaneText(served[route]), want)
				}
				if prepared := env.prepareStartsLane(base, route); prepared != want {
					t.Errorf("%s: prepare accepts %v, want %v", route, prepared, want)
				}
			}
			if prepared := env.prepareStartsLane(base, "std-claude"); prepared != tc.standard {
				t.Errorf("std-claude: prepare accepts %v, want %v", prepared, tc.standard)
			}
			if row := env.routesDocument().Standard.Routes[0]; startsLaneText(row.StartsLane) != "true" {
				t.Errorf("a standard route answered for one loop's lanes: %s", startsLaneText(row.StartsLane))
			}
			requireNoCheckpoint(t, env.entry.StateDir, "example-source")
		})
	}
}

func TestCheckpointReviewSaysWhyTheLaneSettingsRefuseTheRoute(t *testing.T) {
	env, base := newStartsLaneEnv(t)
	w := env.post(base+"prepare", map[string]any{"route": "own-codex", "spawnSuccessor": true}, env.formToken(), env.session)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "This route runs on Codex, but this loop's lanes run on Claude Code. Choose another route, or change the lane provider") {
		t.Errorf("with a successor: %d %s", w.Code, w.Body.String())
	}
	if reply := env.prepareSuccessor(base, "own-codex", false); reply.Form == "" {
		t.Error("a checkpoint without a successor was not prepared")
	}
}

func TestCheckpointConfirmRechecksTheLaneSettings(t *testing.T) {
	for _, changed := range []bool{true, false} {
		env, base := newStartsLaneEnv(t)
		reply := env.prepareSuccessor(base, "own-claude", true)
		if changed {
			env.enableLanes("codex", false)
		}
		result := env.confirmSuccessor(base, map[string]any{"form": reply.Form})
		if !changed {
			if result.Outcome != "done" || env.startCalls != 1 {
				t.Errorf("unchanged settings: %+v with %d starts", result, env.startCalls)
			}
			continue
		}
		if result.Outcome != "review_again" || env.startCalls != 0 {
			t.Errorf("changed settings: %+v with %d starts", result, env.startCalls)
		}
		requireNoCheckpoint(t, env.entry.StateDir, "example-source")
	}
}

func TestStartsLaneWhenTheLaneSettingsDoNotApplyOrCannotBeRead(t *testing.T) {
	env, _ := newStartsLaneEnv(t)
	if err := nativelane.Disable(env.entry.StateDir); err != nil {
		t.Fatal(err)
	}
	served := env.loopStartsLane()
	if startsLaneText(served["own-codex"]) != "true" || startsLaneText(served["own-codex-folder"]) != "false" {
		t.Errorf("lanes off: own-codex %s, own-codex-folder %s", startsLaneText(served["own-codex"]), startsLaneText(served["own-codex-folder"]))
	}
	if err := os.WriteFile(filepath.Join(nativelane.Dir(env.entry.StateDir), "lanes.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	served = env.loopStartsLane()
	if startsLaneText(served["own-claude"]) != "absent" || startsLaneText(served["own-codex-folder"]) != "false" {
		t.Errorf("record unreadable: own-claude %s, own-codex-folder %s", startsLaneText(served["own-claude"]), startsLaneText(served["own-codex-folder"]))
	}
}
