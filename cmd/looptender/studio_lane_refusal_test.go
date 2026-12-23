package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
)

func TestStudioSaysLaneRefusalsInPlainWords(t *testing.T) {
	odd := filepath.Join(t.TempDir(), "example[1]")
	if err := os.Mkdir(odd, 0o700); err != nil {
		t.Fatal(err)
	}
	claude := config.Agent{Adapter: "claude", Claude: &config.Claude{}}
	codex := func(sandbox string, args ...string) config.Agent {
		return config.Agent{Adapter: "codex", Codex: &config.Codex{Sandbox: sandbox, ExtraArgs: args}}
	}
	codexLanes := nativelane.File{LaneProvider: "codex"}
	gitLanes := nativelane.File{LaneProvider: "codex", LaneGit: true}
	for _, tc := range []struct {
		name           string
		lanes          nativelane.File
		agent          config.Agent
		terminal, want string
	}{
		{"provider", codexLanes, claude, "native lanes: route provider \"claude-code\" is not this loop's lane provider \"codex\"; a person names another lane provider with `looptender lanes enable --provider`",
			"This route runs on Claude Code, but this loop's lanes run on Codex. Choose another route, or change the lane provider from a terminal with `looptender lanes enable --provider claude-code`."},
		{"provider without lanes", codexLanes, config.Agent{Adapter: "cursor"}, "native lanes: route provider \"cursor\" is not this loop's lane provider \"codex\"; a person names another lane provider with `looptender lanes enable --provider`",
			"This route runs on Grok Build, but this loop's lanes run on Codex. Choose another route."},
		{"lane Git", gitLanes, claude, "native lanes: lane Git is for Codex lanes only",
			"This route runs on Claude Code, but this loop's lanes run on Codex. Choose another route, or change the lane provider from a terminal with `looptender lanes enable --provider claude-code`."},
		{"lane Git folder", gitLanes, codex("workspace-write"), "native lanes: a lane profile path cannot carry quotes, backslashes, glob characters or control characters",
			"This loop's lanes use lane Git, which cannot be set up in the loop's state folder. Turn lane Git off from a terminal with `looptender lanes enable`, without `--lane-git`."},
		{"conversation", codexLanes, config.Agent{Adapter: "bb", Provider: "codex"}, "native lanes: route adapter \"bb\" (provider \"codex\") is not supported yet; this build runs headless Claude Code and Codex lanes only",
			"This route cannot run a Looptender lane, which needs a headless Claude Code or Codex route. Choose another route."},
		{"sandbox", codexLanes, codex(""), "native lanes: a Codex lane route needs sandbox: workspace-write; this route's sandbox is unset (Codex's read-only default)",
			"This route does not use the workspace-write sandbox, which a Codex lane needs. Choose another route, or change this route's sandbox."},
		{"argument", codexLanes, codex("workspace-write", "--add-dir", "/private/example"), "native lanes: a Codex lane route cannot carry --add-dir in extra_args; the lane's sandbox and folders are the ones shown at lanes enable",
			"This route sets --add-dir in its extra arguments, which a lane may not do. Choose another route, or remove it from this one."},
		{"setting", codexLanes, codex("workspace-write", "-c", "approval_policy=never"), "native lanes: a Codex lane route cannot set \"approval_policy\" in extra_args; the lane's sandbox, approvals and folders are the ones shown at lanes enable",
			"This route sets approval_policy in its extra arguments, which a lane may not do. Choose another route, or remove it from this one."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.lanes.CheckLaneRoute(odd, tc.agent)
			if err == nil || err.Error() != tc.terminal {
				t.Errorf("terminal text %v, want %q", err, tc.terminal)
			}
			if got := studioPlainLaneRefusal(err, "This route"); got == nil || got.Error() != tc.want {
				t.Errorf("Studio says %v, want %q", got, tc.want)
			}
		})
	}
	if got := studioPlainLaneRefusal(nativelane.ErrMetered, "This route").Error(); strings.Contains(got, "native lanes") {
		t.Errorf("metered: %q", got)
	}
	other := errors.New("example failure")
	if studioPlainLaneRefusal(other, "This route") != other || studioLaneStartFailure("The lane could not be started", other) != "The lane could not be started: example failure" {
		t.Error("an error that is not a lane refusal was reworded")
	}
}
