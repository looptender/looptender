package main

import (
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func TestStatusHoldStepSaysWhatToDo(t *testing.T) {
	acp := config.Agent{Adapter: "cursor", Cursor: &config.Cursor{CLI: "grok", Transport: config.CursorTransportACP, Env: map[string]string{"GROK_HOME": "/home/example/grok"}}}
	printed := config.Agent{Adapter: "cursor", Cursor: &config.Cursor{CLI: "agent"}}
	for name, tc := range map[string]struct {
		agent   config.Agent
		note    string
		awaits  bool
		want    string
		command bool
	}{
		"a question over ACP":     {acp, decide.DeferredInteractionReason, true, "settle it there, then resume", true},
		"a question, antigravity": {config.Agent{Adapter: "antigravity", Antigravity: &config.Antigravity{}}, decide.DeferredInteractionReason, true, "settle it there, then resume", true},
		"no sign-in, ACP":         {acp, decide.AuthErrorReason, true, "sign in to Grok Build. Run ", false},
		"no sign-in, print":       {printed, decide.AuthErrorReason, true, "sign in to Grok Build. Run ", false},
		"sign-in needed":          {acp, decide.SignInReason("Grok Build"), true, "Run GROK_HOME=/home/example/grok grok login in a terminal of your own", false},
		"no sign-in, codex":       {config.Agent{Adapter: "codex", Codex: &config.Codex{}}, decide.AuthErrorReason, true, "", false},
		"another note":            {acp, "a fictional note", true, "", false},
		"not held":                {acp, decide.AuthErrorReason, false, "", false},
	} {
		cfg := &config.Config{Loop: config.Loop{StateDir: t.TempDir(), Agent: tc.agent}}
		got := statusHoldStep(cfg, state.File{}, control.File{AwaitingUser: tc.awaits, Note: tc.note})
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) || strings.Contains(got, "looptender open -c ") != tc.command {
			t.Errorf("%s: %q", name, got)
		}
		if got == "" {
			continue
		}
		if step := statusNextStep(statusOut{ControlState: "awaiting user", holdStep: got}); step != got {
			t.Errorf("%s: the summary says %q", name, step)
		}
	}
}
