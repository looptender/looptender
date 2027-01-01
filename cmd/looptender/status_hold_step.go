package main

import (
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func statusHoldStep(cfg *config.Config, st state.File, ctl control.File) string {
	if !ctl.AwaitingUser {
		return ""
	}
	target := openTargetOf(cfg, st)
	if !target.known {
		return ""
	}
	switch {
	case ctl.Note == decide.DeferredInteractionReason && openSessionKeptACP(target.agent):
		return "a person is needed: the agent asked for a permission or an answer, which was cancelled. Open the session with looptender open -c " + shellQuote(cfg.Path()) + ", settle it there, then resume"
	case target.agent.Adapter == "cursor" && ctl.Note == decide.AuthErrorReason:
		return "a person is needed: Grok Build is not signed in. Sign in with Grok Build's own login command for the GROK_HOME this route uses, then resume"
	}
	return ""
}
